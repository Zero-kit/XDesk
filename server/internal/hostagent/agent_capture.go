package hostagent

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
	"xdesk/server/internal/displayprotocol"

	"xdesk/server/internal/messages"
)

type preferAV1Key struct{}

// State belongs to one capture generation. A late callback from a stopped
// encoder must never overwrite the settings of another capture or peer.
type captureState struct {
	ErrorCode string `json:"error_code,omitempty"`
	Error     string `json:"error,omitempty"`
	Type      string `json:"type"`
	OS        string `json:"os,omitempty"`
	Quality   string `json:"quality,omitempty"`
	FPS       int    `json:"fps_cap,omitempty"`
	Bitrate   int    `json:"bitrate_kbps,omitempty"`
	Pipeline  string `json:"pipeline,omitempty"`
	Rotation  int    `json:"degrees"`
	Chroma444 bool   `json:"chroma_444,omitempty"`
}

func (a *Agent) sendCaptureState(ps *peerSession, state captureState) {
	state.Type = "stream.state"
	state.OS = runtime.GOOS
	if !state.Chroma444 && strings.Contains(strings.ToLower(state.Pipeline), "444") {
		state.Chroma444 = true
	}
	if state.Error != "" {
		state.ErrorCode = state.Error
		state.Error = messages.Text(state.ErrorCode, nil, state.Error, false)
	}
	raw, _ := json.Marshal(state)
	a.sendCtrlJSON(ps, raw)
	if state.Error != "" {
		status, _ := messages.Marshal(map[string]any{"type": "host.status", "status": "error", "error": state.ErrorCode})
		a.sendCtrlJSON(ps, status)
	}
	if state.FPS > 0 {
		rotation, _ := json.Marshal(map[string]any{"type": "video.rotation", "degrees": state.Rotation})
		a.sendCtrlJSON(ps, rotation)
	}
}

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

func nativeWindowsCapture() bool {
	return os.Getenv("XDESK_ENCODER") == "native" || os.Getenv("XDESK_NATIVE_ONLY") == "1" || os.Getenv("XDESK_DISABLE_FFMPEG_HW") == "1"
}

func captureFailure() string {
	if runtime.GOOS == "windows" {
		if nativeWindowsCapture() {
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
	if id == 0 && (runtime.GOOS == "darwin" || runtime.GOOS == "windows") {
		for _, d := range ListDisplays() {
			if d.IsMain {
				id = d.ID
				break
			}
		}
	}
	a.switchDisplayLocked(ps, id)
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
func (a *Agent) selectOutput(ps *peerSession, id uint32) {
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
	a.switchDisplayLocked(ps, id)
}
func (a *Agent) switchDisplayLocked(ps *peerSession, displayID uint32) {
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
	ps.capLock.Lock()
	ps.activeDisplayID = displayID
	ps.keyframes = make(chan struct{}, 1)
	ps.bitrateCh = make(chan int, 1)
	ps.lastKey = time.Time{}
	capCtx, capCancel := context.WithCancel(ps.rootCtx)
	capCtx = context.WithValue(capCtx, captureControlKey{}, captureControl{
		display:      displayID,
		refresh:      ps.keyframes,
		bitrate:      ps.bitrateCh,
		remoteCursor: ps.remoteCursor,
		chroma444:    ps.chroma444,
	})
	done := make(chan struct{})
	ps.capCancel = capCancel
	ps.capDone = done
	ps.firstFrame = new(atomic.Bool)
	capCtx = context.WithValue(capCtx, firstFrameKey{}, ps.firstFrame)
	ps.applied = captureState{}
	quality := ps.targetQuality
	if ps.targetCodec == codecAV1 && (ps.relayWS != nil || ps.quicConn != nil) {
		capCtx = context.WithValue(capCtx, preferAV1Key{}, true)
	}
	if qw, ok := ps.videoTrack.(*quicSampleWriter); ok {
		qw.forceH264.Store(ps.targetCodec == codecH264)
	}
	if ww, ok := ps.videoTrack.(*wsSampleWriter); ok {
		ww.preferHEVC.Store(ps.wsHEVC && ps.targetCodec != codecH264)
	}
	// A recovery attempt must not rejoin the encoder it is trying to replace.
	if runtime.GOOS == "windows" && time.Since(ps.lastRestart) > 10*time.Second && os.Getenv("XDESK_DISABLE_SHARED_GPU") != "1" {
		capCtx = context.WithValue(capCtx, poolKey{}, &a.gpu)
	}
	track := ps.videoTrack
	fps := ps.targetFPS
	if fps <= 0 {
		fps = a.cfg.FPS
	}
	bitrate := ps.targetBitrateKbps
	if bitrate <= 0 {
		bitrate = a.cfg.BitrateKbps
	}
	if ps.abr != nil {
		if cur := ps.abr.Current(); cur > 0 && cur < bitrate {
			bitrate = cur
		}
	}
	ps.capLock.Unlock()

	hz := 0
	if displayID == 0 {
		hz = PrimaryRefreshRate()
	} else {
		for _, d := range ListDisplays() {
			if d.ID == displayID {
				hz = d.RefreshRate
				break
			}
		}
	}
	fps = captureFPS(fps, hz)
	ps.capLock.Lock()
	if ps.background {
		fps = min(fps, 5)
	}
	ps.capLock.Unlock()
	a.sendCaptureState(ps, captureState{})
	capCtx = context.WithValue(capCtx, captureCallbackKey{}, func(state captureState) {
		ps.capLock.Lock()
		defer ps.capLock.Unlock()
		if ps.capDone != done || capCtx.Err() != nil {
			return
		}
		if state.Bitrate == bitrate {
			state.Quality = quality
		}
		ps.applied = state
		a.sendCaptureState(ps, state)
		if state.FPS > 0 {
			log.Printf("[capture] active pipeline=%s quality=%s fps_cap=%d target_kbps=%d", state.Pipeline, state.Quality, state.FPS, state.Bitrate)
		}
	})

	if track != nil {
		if !a.captures.begin(done, capCancel) {
			capCancel()
			close(done)
			return
		}
		meter := &captureCounters{}
		capCtx = context.WithValue(capCtx, captureCounterKey{}, meter)
		go a.reportRates(capCtx, ps, meter)
		go func() {
			defer a.captures.end(done)
			defer capCancel()
			var audio SampleWriter
			if ps.audioTrack != nil {
				audio = sessionAudioWriter{ps}
			}
			StartScreenCaptureOnDisplay(capCtx, track, audio, displayID, fps, bitrate)
			if capCtx.Err() == nil {
				notifyCapture(capCtx, captureState{Error: captureFailure()})
			}
		}()
	} else {
		close(done)
	}
	a.sendDisplayList(ps)
}
