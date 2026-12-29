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

// State belongs to one capture generation. A late callback from a stopped
// encoder must never overwrite the settings of another capture or peer.
type captureState struct {
	CanSendCAD         bool   `json:"can_send_cad"`
	ErrorCode          string `json:"error_code,omitempty"`
	Error              string `json:"error,omitempty"`
	Type               string `json:"type"`
	OS                 string `json:"os,omitempty"`
	Quality            string `json:"quality,omitempty"`
	FPS                int    `json:"fps_cap,omitempty"`
	Bitrate            int    `json:"bitrate_kbps,omitempty"`
	TargetKbps         int    `json:"target_kbps,omitempty"`
	EncoderKbps        int    `json:"encoder_kbps,omitempty"`
	Pipeline           string `json:"pipeline,omitempty"`
	Rotation           int    `json:"degrees"`
	HDR10              bool   `json:"hdr10"`
	AV1Fallback        bool   `json:"av1_fallback,omitempty"`
	Chroma444          bool   `json:"chroma_444"`
	RequestedChroma444 bool   `json:"requested_chroma_444"`
	CursorUnavailable  bool   `json:"remote_cursor_unavailable,omitempty"`
	CursorOverlay      bool   `json:"cursor_overlay"`
	cursorIncluded     bool
	encodedCodec       string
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

const backgroundFPS = 1

func captureFPS(requested, hz int) int {
	if requested <= 0 {
		if hz <= 1 {
			return 60
		}
		return min(hz, 120)
	}
	if hz > 1 {
		return min(requested, hz)
	}
	return requested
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
		visible[i].Removable = visible[i].Managed && (owned || displays[i].automatic)
	}
	payload, _ := json.Marshal(displayprotocol.Snapshot{
		Type: "displays.list", Displays: visible, ActiveID: active,
	})
	a.sendCtrlJSON(ps, payload)
}

func nativeWindowsCapture(encoder string) bool {
	return encoder == "native" || os.Getenv("XDESK_NATIVE_ONLY") == "1" || os.Getenv("XDESK_DISABLE_FFMPEG_HW") == "1"
}

func captureFailure(encoder string) string {
	if runtime.GOOS == "windows" {
		if nativeWindowsCapture(encoder) {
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
	for _, d := range displays {
		selected := d.ID == displayID
		if displayID == 0 {
			// Linux reports a single capture output, even if XRandR has
			// no primary output configured.
			selected = d.IsMain || runtime.GOOS == "linux"
		}
		if selected {
			hz = d.RefreshRate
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
	ctrl := captureControl{
		peer:          ps,
		encoder:       encoder,
		inputs:        &a.inputs,
		display:       displayID,
		refresh:       ps.keyframes,
		bitrate:       ps.bitrateCh,
		ceiling:       ps.captureCeiling,
		abr:           ps.abr,
		remoteCursor:  ps.remoteCursor,
		cursorOverlay: ps.cursorOverlay,
		chroma444:     ps.chroma444,
		av1:           ps.targetCodec == codecAV1,
		autoAV1:       ps.autoAV1,
		hdr10:         ps.hdr10 && supportsHDR10(ps.relayWS != nil || ps.quicConn != nil, ps.targetCodec, ps.chroma444),
	}
	capCtx = context.WithValue(capCtx, captureControlKey{}, ctrl)
	done := make(chan struct{})
	ps.capCancel = capCancel
	ps.capDone = done
	ps.firstFrame = new(atomic.Bool)
	capCtx = context.WithValue(capCtx, firstFrameKey{}, ps.firstFrame)
	ps.applied = captureState{}
	ps.cursorAckPending.Store(false)
	if qw, ok := ps.videoTrack.(*quicSampleWriter); ok {
		qw.forceH264.Store(ps.targetCodec == codecH264 || !allowHEVC(ps.hevcHint, true, ctrl.hdr10))
	}
	if ww, ok := ps.videoTrack.(*wsSampleWriter); ok {
		ww.preferHEVC.Store(allowHEVC(ps.hevcHint, false, ctrl.hdr10) && ps.targetCodec != codecH264)
	}
	// A recovery attempt must not rejoin the encoder it is trying to replace.
	if runtime.GOOS == "windows" && time.Since(ps.lastRestart) > 10*time.Second && os.Getenv("XDESK_DISABLE_SHARED_GPU") != "1" {
		capCtx = context.WithValue(capCtx, poolKey{}, &a.gpu)
	}
	track := ps.videoTrack
	_, isRTC := track.(*rtcWriter)
	fps := ps.targetFPS
	if fps <= 0 {
		fps = a.cfg.FPS
	}
	ps.capLock.Unlock()
	bitrate := ctrl.openBitrate(a.cfg.BitrateKbps)

	fps = captureFPS(fps, hz)
	ps.capLock.Lock()
	if ps.background {
		fps = min(fps, backgroundFPS)
	}
	ps.capLock.Unlock()
	a.publishCaptureState(ps, done)
	capCtx = context.WithValue(capCtx, captureCallbackKey{}, func(state captureState) {
		ps.capLock.Lock()
		if ps.capDone != done || capCtx.Err() != nil {
			ps.capLock.Unlock()
			return
		}
		// Only an encoder callback can update the confirmed setting. Sending
		// an ABR request to a channel leaves the previous setting visible.
		state.EncoderKbps = state.Bitrate
		state.RequestedChroma444 = ctrl.chroma444
		state.AV1Fallback = ctrl.av1 && ps.targetCodec == codecAV1 && state.encodedCodec != "" && state.encodedCodec != codecAV1
		// Pool members can request different cursors. The original peer
		// preference survives a capture-local fallback to a bare MFT surface.
		ps.confirmCursor(&state, ctrl.remoteCursor)
		if state.FPS > 0 {
			a.recordCodec(state.encodedCodec)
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
		if !a.captures.begin(done, capCancel) {
			capCancel()
			close(done)
			return
		}
		meter := newCaptureCounters(ps)
		capCtx = context.WithValue(capCtx, captureCounterKey{}, meter)
		if !ps.assistance() {
			go a.reportRates(capCtx, ps, meter)
		}
		go func() {
			defer a.captures.end(done)
			defer capCancel()
			var audio SampleWriter
			if ps.audioTrack != nil {
				audio = sessionAudioWriter{ps}
			}
			// Do not feed a native AVC encoder into a negotiated AV1 track.
			if !ctrl.av1 || runtime.GOOS == "windows" || runtime.GOOS == "linux" || !isRTC {
				StartScreenCaptureOnDisplay(capCtx, track, audio, displayID, fps, bitrate)
			}
			if capCtx.Err() == nil {
				notifyCapture(capCtx, captureState{Error: captureError(track, ctrl.encoder)})
			}
		}()
	} else {
		close(done)
	}
	a.sendDisplaySnapshot(ps, displays)
}
