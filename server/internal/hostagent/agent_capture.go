package hostagent

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"xdesk/server/internal/displayprotocol"
	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/winservice"
	"xdesk/server/internal/messages"
)

func supportsHDR10(variableCodec bool, codec string, chroma444 bool) bool {
	return variableCodec && codec == codecHEVC && !chroma444
}

func captureError(track SampleWriter, encoder string) string {
	if rtc, ok := track.(*rtcWriter); ok {
		switch rtc.codec {
		case codecAV1:
			return "av1_unavailable"
		case codecHEVC:
			return "hevc_unavailable"
		}
	}
	return captureFailure(encoder)
}

// Snapshot after serializing publication so a delayed publisher cannot send
// settings older than those already published. Encoder callbacks are tied to
// their capture generation.
func (a *Agent) publishCaptureState(ps *peerSession, generation chan struct{}) {
	ps.captureStateSend.Lock()
	defer ps.captureStateSend.Unlock()
	ps.capLock.Lock()
	current, state, revision := ps.capDone, ps.applied, ps.cursorOverlayRev
	if generation != nil && current != generation {
		ps.capLock.Unlock()
		return
	}
	portal := ps.portal.Load()
	orderCursor := portal != nil && state.Pipeline != "" && state.Error != "av1_unavailable" && state.Error != "hevc_unavailable"
	if orderCursor {
		ps.cursorAckPending.Store(true)
		if !ps.cursorPositionSend.TryLock() {
			ps.capLock.Unlock()
			return
		}
	}
	ps.capLock.Unlock()

	if state.Error == "av1_unavailable" || state.Error == "hevc_unavailable" {
		// The controller handles these machine codes by renegotiating AVC.
		// Do not first show a generic capture error containing the raw code.
		status, _ := json.Marshal(map[string]any{"type": "host.status", "status": "error", "error": state.Error})
		a.sendCtrlJSON(ps, status)
		return
	}
	snapshot := state
	state.Type = "stream.state"
	state.OS = runtime.GOOS
	state.CanSendCAD = !ps.assistance() && winservice.CanSendCtrlAltDel()
	state.TargetKbps = state.Bitrate
	if ps.abr != nil && supportsAdaptiveBitrate(state.Pipeline) {
		state.TargetKbps = ps.abr.Current()
	}
	if state.Error != "" {
		state.ErrorCode = state.Error
		state.Error = messages.Text(state.ErrorCode, nil, state.Error, false)
	}
	raw, _ := json.Marshal(state)
	if orderCursor {
		sent := ps.sendControl(ps.rootCtx, raw, false, false)
		ps.capLock.Lock()
		if current == ps.capDone && portal == ps.portal.Load() && revision == ps.cursorOverlayRev && snapshot == ps.applied {
			ps.cursorAckPending.Store(!sent)
		}
		ps.cursorPositionSend.Unlock()
		ps.capLock.Unlock()
	} else {
		a.sendCtrlJSON(ps, raw)
	}
	if state.Error != "" {
		status, _ := messages.Marshal(map[string]any{"type": "host.status", "status": "error", "error": state.ErrorCode})
		a.sendCtrlJSON(ps, status)
	}
	if state.FPS > 0 {
		rotation, _ := json.Marshal(map[string]any{"type": "video.rotation", "degrees": state.Rotation})
		a.sendCtrlJSON(ps, rotation)
	}
}

func (a *Agent) sendDisplayList(ps *peerSession) {
	a.sendDisplaySnapshot(ps, ListDisplays())
}
func (a *Agent) sendDisplaySnapshot(ps *peerSession, displays []DisplayInfo) {
	ps.capLock.Lock()
	active := ps.activeDisplayID
	ps.capLock.Unlock()
	if active == 0 {
		for _, d := range displays {
			if d.IsMain {
				active = d.ID
				break
			}
		}
	}
	visible := wireDisplays(displays)
	for i := range visible {
		_, owned := ps.manualDisplays.Load(visible[i].ID)
		visible[i].Removable = visible[i].Managed && (owned || displays[i].Automatic)
	}
	payload, _ := json.Marshal(displayprotocol.Snapshot{
		Type: "displays.list", Displays: visible, ActiveID: active,
	})
	a.sendCtrlJSON(ps, payload)
}

func captureFailure(encoder string) string {
	if runtime.GOOS == "windows" {
		if capture.NativeWindows(encoder) {
			return "capture_native"
		}
		return "capture_gpu"
	}
	if runtime.GOOS == "darwin" {
		return "capture_mac"
	}
	return "capture_stopped"
}

// Read the current ID *after* taking both locks. A queued quality or
// transport change must never resurrect an output retired by hotplug.
func (a *Agent) startCapture(ps *peerSession, onlyIfIdle bool) {
	a.displayRoute.RLock()
	defer a.displayRoute.RUnlock()
	ps.switchLock.Lock()
	defer ps.switchLock.Unlock()
	ps.capLock.Lock()
	id, running := ps.activeDisplayID, ps.capDone != nil
	ps.capLock.Unlock()
	if onlyIfIdle && running {
		return
	}
	a.switchDisplayLocked(ps, id, nil, runtime.GOOS == "darwin" || runtime.GOOS == "windows")
}

func (a *Agent) stopCapture(ps *peerSession) {
	ps.switchLock.Lock()
	defer ps.switchLock.Unlock()
	ps.capLock.Lock()
	prevCancel := ps.capCancel
	prevDone := ps.capDone
	ps.capCancel = nil
	ps.capDone = nil
	ps.capLock.Unlock()
	if prevCancel != nil {
		prevCancel()
		if prevDone != nil {
			select {
			case <-prevDone:
			case <-time.After(2 * time.Second):
			}
		}
	}
}

// Caller holds extension.mu, including during validation of the selected ID.
func (a *Agent) selectOutput(ps *peerSession, id uint32, displays []DisplayInfo) {
	ps.switchLock.Lock()
	defer ps.switchLock.Unlock()
	ps.capLock.Lock()
	old := ps.activeDisplayID
	ps.capLock.Unlock()
	if id == a.extension.automatic || id == a.extension.owned {
		ps.migratingFrom = 0
	} else if old != 0 && (old == a.extension.automatic || old == a.extension.owned) {
		ps.migratingFrom = old
	}
	a.switchDisplayLocked(ps, id, displays, false)
}
func (a *Agent) switchDisplayLocked(ps *peerSession, displayID uint32, displays []DisplayInfo, resolvePrimaryID bool) {
	if ps.rootCtx.Err() != nil {
		return
	}
	ps.capLock.Lock()
	prevCancel := ps.capCancel
	prevDone := ps.capDone
	ps.capCancel = nil
	ps.capDone = nil
	ps.capLock.Unlock()

	if prevCancel != nil {
		prevCancel()
		if prevDone != nil {
			select {
			case <-prevDone:
			case <-time.After(2 * time.Second):
			}
		}
	}

	if ps.rootCtx.Err() != nil {
		return
	}
	if displays == nil {
		displays = ListDisplays()
	}
	hz := 0
	physical := false
	for _, d := range displays {
		selected := d.ID == displayID
		if displayID == 0 {
			// Linux reports a single capture output, even if XRandR has
			// no primary output configured.
			selected = d.IsMain || runtime.GOOS == "linux"
		}
		if selected {
			hz = d.RefreshRate
			physical = d.ID != 0 && !d.IsVirtual && !d.Managed && !d.Automatic
			if displayID == 0 && resolvePrimaryID {
				displayID = d.ID
			}
			break
		}
	}
	if displayID == 0 && hz == 0 && runtime.GOOS != "linux" {
		hz = PrimaryRefreshRate()
	}
	encoder := winservice.EncoderPreference(a.cfg.SessionSettings)
	ps.capLock.Lock()
	ps.activeDisplayID = displayID
	ps.keyframes = make(chan struct{}, 1)
	ps.bitrateCh = make(chan int, 1)
	ps.lastKey = time.Time{}
	capCtx, capCancel := context.WithCancel(ps.rootCtx)
	ctrl := capture.Options{
		Inactive: func() bool { return ps.probing.Load() || ps.standby.Load() },
		Encoder:  encoder,

		Display:       displayID,
		Refresh:       ps.keyframes,
		Bitrate:       ps.bitrateCh,
		Ceiling:       ps.captureCeiling,
		ABR:           ps.abr,
		RemoteCursor:  ps.remoteCursor,
		CursorOverlay: ps.cursorOverlay,
		Chroma444:     ps.chroma444,
		AV1:           ps.targetCodec == codecAV1,
		AutoAV1:       ps.autoAV1,
		HDR10:         ps.hdr10 && supportsHDR10(ps.relayWS != nil || ps.quicConn != nil, ps.targetCodec, ps.chroma444),
	}
	capCtx = capture.WithOptions(capCtx, ctrl)
	done := make(chan struct{})
	ps.capCancel = capCancel
	ps.capDone = done
	ps.firstFrame = new(atomic.Bool)
	capCtx = capture.WithFirstFrame(capCtx, ps.firstFrame)
	ps.applied = capture.State{}
	ps.cursorAckPending.Store(false)
	if qw, ok := ps.videoTrack.(*quicSampleWriter); ok {
		qw.forceH264.Store(ps.targetCodec == codecH264 || !allowHEVC(ps.hevcHint, true, ctrl.HDR10))
	}
	if ww, ok := ps.videoTrack.(*wsSampleWriter); ok {
		ww.preferHEVC.Store(allowHEVC(ps.hevcHint, false, ctrl.HDR10) && ps.targetCodec != codecH264)
	}
	// A recovery attempt must not rejoin the encoder it is trying to replace.
	if runtime.GOOS == "windows" && time.Since(ps.lastRestart) > 10*time.Second && os.Getenv("XDESK_DISABLE_SHARED_GPU") != "1" {
		capCtx = capture.WithPool(capCtx, &a.gpu)
	}
	track := ps.videoTrack
	_, isRTC := track.(*rtcWriter)
	fps := ps.targetFPS
	if fps <= 0 {
		fps = a.cfg.FPS
	}
	ps.capLock.Unlock()
	bitrate := ctrl.OpenBitrate(a.cfg.BitrateKbps)

	fps = capture.FPS(fps, hz)
	ps.capLock.Lock()
	if ps.background {
		fps = min(fps, capture.BackgroundFPS)
	}
	ps.capLock.Unlock()
	a.publishCaptureState(ps, done)
	capCtx = capture.WithObserver(capCtx, func(state capture.State) {
		ps.capLock.Lock()
		if ps.capDone != done || capCtx.Err() != nil {
			ps.capLock.Unlock()
			return
		}
		// Only an encoder callback can update the confirmed setting. Sending
		// an ABR request to a channel leaves the previous setting visible.
		state.EncoderKbps = state.Bitrate
		state.RequestedChroma444 = ctrl.Chroma444
		state.AV1Fallback = ctrl.AV1 && ps.targetCodec == codecAV1 && state.EncodedCodec != "" && state.EncodedCodec != codecAV1
		// Pool members can request different cursors. The original peer
		// preference survives a capture-local fallback to a bare MFT surface.
		ps.confirmCursor(&state, ctrl.RemoteCursor)
		if state.FPS > 0 {
			a.recordCodec(state.EncodedCodec)
			state.Quality = ps.targetQuality
		}
		ps.applied = state
		if state.CursorOverlay {
			ps.cursorAckPending.Store(true)
		}
		ps.capLock.Unlock()
		a.publishCaptureState(ps, done)
		if state.FPS > 0 {
			log.Printf("[capture] active pipeline=%s quality=%s fps_cap=%d encoder_kbps=%d", state.Pipeline, state.Quality, state.FPS, state.Bitrate)
		}
	})

	if track != nil {
		if !a.captures.Begin(done, capCancel) {
			capCancel()
			close(done)
			return
		}
		meter := newCaptureCounters(ps)
		capCtx = capture.WithMeter(capCtx, meter)
		if !ps.assistance() {
			go a.reportRates(capCtx, ps, meter)
		}
		go func() {
			defer a.captures.End(done)
			defer capCancel()
			var audio SampleWriter
			if ps.audioTrack != nil {
				audio = sessionAudioWriter{ps}
			}
			// Do not feed a native AVC encoder into a negotiated AV1 track.
			if !ctrl.AV1 || runtime.GOOS == "windows" || runtime.GOOS == "linux" || !isRTC {
				defer a.trackDisplayPower(capCtx, ps, physical)()
				capture.StartScreenCaptureOnDisplay(withCapturePlatform(capCtx, a, ps), track, audio, displayID, fps, bitrate)
			}
			if capCtx.Err() == nil {
				capture.Notify(capCtx, capture.State{Error: captureError(track, ctrl.Encoder)})
			}
		}()
	} else {
		close(done)
	}
	a.sendDisplaySnapshot(ps, displays)
}

func (ps *peerSession) captureCeiling() int {
	ps.capLock.Lock()
	defer ps.capLock.Unlock()
	return ps.targetBitrateKbps
}

func (ps *peerSession) requestKeyframe() {
	ps.capLock.Lock()
	defer ps.capLock.Unlock()
	if time.Since(ps.lastKey) < 300*time.Millisecond {
		return
	}
	select {
	case ps.keyframes <- struct{}{}:
		ps.lastKey = time.Now()
	default:
	}
}
func (ps *peerSession) mouseAbsolute(x, y float64) {
	if p := ps.portal.Load(); p != nil {
		p.send('A', x, y)
		return
	}
	ps.capLock.Lock()
	id := ps.activeDisplayID
	ps.capLock.Unlock()
	injectMouseOnDisplay(id, x, y)
}

func absoluteAxis(v float64, offset, size, origin, total int) int32 {
	if total < 2 || size < 1 {
		return 0
	}
	pixel := float64(offset-origin) + min(1.0, max(0.0, v))*float64(size-1)
	return int32(min(65535.0, max(0.0, pixel*65535/float64(total-1))) + 0.5)
}

func wireDisplays(inventory []DisplayInfo) []displayprotocol.Display {
	displays := make([]displayprotocol.Display, 0, len(inventory))
	for _, d := range inventory {
		displays = append(displays, displayprotocol.Display{
			ID: d.ID, Name: d.Name, NameEN: d.NameEN, Width: d.Width, Height: d.Height,
			RefreshRate: d.RefreshRate, IsMain: d.IsMain, IsVirtual: d.IsVirtual,
			Managed: d.Managed, Modes: d.Modes,
		})
	}
	return displays
}
