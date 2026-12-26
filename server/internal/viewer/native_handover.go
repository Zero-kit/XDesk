package viewer

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	nativeProbeTimeout  = 12 * time.Second
	nativeProbeMedia    = 2500 * time.Millisecond
	nativeRenderTimeout = 4 * time.Second
	nativeWarmRelay     = 6 * time.Second
)

// nativeHandover keeps signaling and packet ownership on each connection. The
// desktop UI and mobile bindings continue to address the original Session.
type nativeHandover struct {
	original Callbacks
	active   atomic.Pointer[Session]
	mu       sync.Mutex
	frameMu  sync.Mutex
	trial    *Session
	done     chan struct{}
	warm     *time.Timer
	render   *time.Timer
	retired  bool
	lastTry  time.Time
	failures int
}

func gatedCallback[T any](enabled func() bool, callback func(T)) func(T) {
	if callback == nil {
		return nil
	}
	return func(value T) {
		if enabled() {
			callback(value)
		}
	}
}

func gatedCallbacks(enabled func() bool, cb Callbacks) Callbacks {
	cb.OnDisplays = gatedCallback(enabled, cb.OnDisplays)
	cb.OnPCM = gatedCallback(enabled, cb.OnPCM)
	cb.OnDisplay = gatedCallback(enabled, cb.OnDisplay)
	cb.OnClipboard = gatedCallback(enabled, cb.OnClipboard)
	cb.OnClipboardImage = gatedCallback(enabled, cb.OnClipboardImage)
	cb.OnStatus = gatedCallback(enabled, cb.OnStatus)
	cb.OnNotice = gatedCallback(enabled, cb.OnNotice)
	cb.OnStats = gatedCallback(enabled, cb.OnStats)
	cb.OnCursorShape = gatedCallback(enabled, cb.OnCursorShape)
	cb.OnVideoRotation = gatedCallback(enabled, cb.OnVideoRotation)
	cb.OnError = gatedCallback(enabled, cb.OnError)
	if call := cb.OnRemoteCursorUnavailable; call != nil {
		cb.OnRemoteCursorUnavailable = func() {
			if enabled() {
				call()
			}
		}
	}
	if call := cb.OnChroma444; call != nil {
		cb.OnChroma444 = func(requested, active bool) {
			if enabled() {
				call(requested, active)
			}
		}
	}
	if call := cb.OnVideoFrame; call != nil {
		cb.OnVideoFrame = func(frame []byte, codec string) {
			if enabled() {
				call(frame, codec)
			}
		}
	}
	if call := cb.OnVideoPresented; call != nil {
		cb.OnVideoPresented = func() {
			if enabled() {
				call()
			}
		}
	}
	if call := cb.OnStreamState; call != nil {
		cb.OnStreamState = func(quality string, fps, bitrate int, pipeline string) {
			if enabled() {
				call(quality, fps, bitrate, pipeline)
			}
		}
	}
	if call := cb.OnCursorImage; call != nil {
		cb.OnCursorImage = func(image string, x, y int) {
			if enabled() {
				call(image, x, y)
			}
		}
	}
	if call := cb.OnCursorState; call != nil {
		cb.OnCursorState = func(locked bool, x, y int) {
			if enabled() {
				call(locked, x, y)
			}
		}
	}
	if call := cb.OnGamepadRumble; call != nil {
		cb.OnGamepadRumble = func(index int, large, small uint8) {
			if enabled() {
				call(index, large, small)
			}
		}
	}
	return cb
}

func (s *Session) routed() *Session {
	if m := s.handover; m != nil {
		if active := m.active.Load(); active != nil {
			return active
		}
	}
	return s
}

func (s *Session) nativeCanProbe() bool {
	if s.hidden.Load() || !s.connected.Load() || !s.gotFirstFrame.Load() || !s.mainDisplay.Load() ||
		s.displayOperation.Load() != nil || s.privacyMode.Load() || s.privacyPending.Load() != nil {
		return false
	}
	pref := s.preferredTransport()
	return pref == "" || pref == "auto"
}

func (s *Session) nativeHandoverIdle() bool {
	if !s.nativeCanProbe() || s.upload.Load() != nil {
		return false
	}
	s.fileClipboardMu.Lock()
	filesBusy := s.fileClipboard != nil && s.fileClipboard.Busy()
	s.fileClipboardMu.Unlock()
	if filesBusy {
		return false
	}
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	return len(s.heldKeys) == 0 && len(s.heldButtons) == 0 && s.inputGamepads == 0
}

func (s *Session) probeNativeDirect(now time.Time) {
	m := s.handover
	if m == nil || s.routed() != s || s.getMode() != "ws-relay" || !s.nativeHandoverIdle() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trial != nil || s.ctx.Err() != nil {
		return
	}
	retry := 5 * time.Second
	if m.failures > 0 {
		retry = 8 * time.Second << min(m.failures-1, 4)
	}
	if !m.lastTry.IsZero() && now.Sub(m.lastTry) < retry {
		return
	}
	s.modeMu.RLock()
	since := s.wsRelaySince
	transportCodec := s.activeCodec
	s.modeMu.RUnlock()
	if since.IsZero() || now.Sub(since) < time.Second || (!strings.EqualFold(transportCodec, "H.264") && !strings.EqualFold(transportCodec, "H.265") && !strings.EqualFold(transportCodec, "AV1")) {
		return
	}
	m.lastTry = now
	originalAttempt := s.attempt.Load()
	s.prefsMu.Lock()
	cfg := s.cfg
	cfg.Quality, cfg.FPSCap = s.ceilingQuality, s.fpsCap
	s.prefsMu.Unlock()
	cfg.ParallelDirect = false
	cfg.TransportMode = "auto"
	cfg.ViewOnly, cfg.Chroma444, cfg.CmdCtrlSwap = s.ViewOnly(), s.chroma444.Load(), s.cmdCtrlSwap.Load()
	cfg.AudioEnabled = false
	cfg.WaitForPresentation = true

	var child *Session
	var mediaDeadline *time.Timer
	callbacks := gatedCallbacks(func() bool { return m.active.Load() == child }, m.original)
	callbacks.OnVideoPresented = func() {
		if s.confirmNativeDirect(child) && m.original.OnVideoPresented != nil {
			m.original.OnVideoPresented()
		}
	}
	callbacks.OnVideoFrame = func(data []byte, codec string) {
		m.frameMu.Lock()
		defer m.frameMu.Unlock()
		// Keep the network handshake budget independent of the time spent
		// receiving two video streams. Stop immediately if the user gets busy.
		if m.active.Load() != child && mediaDeadline == nil {
			mediaDeadline = time.AfterFunc(nativeProbeMedia, func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				if m.trial == child && m.active.Load() != child {
					child.cancel()
				}
			})
		}
		if m.active.Load() != child && !s.nativeHandoverIdle() {
			child.cancel()
			return
		}
		if m.active.Load() != child && strings.EqualFold(codec, transportCodec) &&
			decoderReady(data, codec) {
			s.promoteNativeDirect(originalAttempt, child)
		}
		if m.active.Load() == child && m.original.OnVideoFrame != nil {
			s.notifyHDR10(child.hdr10Active.Load(), m.original.OnHDR10)
			m.original.OnVideoFrame(data, codec)
			if !s.cfg.WaitForPresentation {
				child.presented()
			}
		}
	}
	child = NewSession(cfg, callbacks)
	child.mediaBytes = s.mediaBytes
	child.candidateFor = originalAttempt.id
	child.probeCodec = strings.ReplaceAll(strings.ToLower(transportCodec), ".", "")
	child.preferH264.Store(child.probeCodec == "h264")
	child.ctx, child.cancel = context.WithCancel(s.ctx)
	m.trial, m.done = child, make(chan struct{})
	go func() {
		timer := time.AfterFunc(nativeProbeTimeout, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.active.Load() != child {
				child.cancel()
			}
		})
		err := child.run()
		timer.Stop()
		m.frameMu.Lock()
		if mediaDeadline != nil {
			mediaDeadline.Stop()
		}
		m.frameMu.Unlock()
		s.completeNativeDirect(child, err)
	}()
}

func (s *Session) promoteNativeDirect(original *attempt, child *Session) {
	m := s.handover
	if pref := s.preferredTransport(); pref != "" && pref != "auto" {
		return
	}
	if !s.nativeHandoverIdle() || !child.directReady() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trial != child || m.active.Load() != nil || s.upload.Load() != nil ||
		!s.live(original) || child.ctx.Err() != nil || s.getMode() != "ws-relay" {
		return
	}
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	if len(s.heldKeys) != 0 || len(s.heldButtons) != 0 || s.inputGamepads != 0 || s.hidden.Load() {
		return
	}
	if !s.sendControlUnchecked(map[string]any{"type": "stream.standby", "standby": true}) {
		return
	}
	if !child.sendControlUnchecked(map[string]any{"type": "stream.promote"}) {
		s.sendControlUnchecked(map[string]any{"type": "stream.standby", "standby": false})
		return
	}
	s.stopFileClipboard()
	// Publish the new route only after applying user changes made while
	// dialing. In particular no input may escape during a view-only switch.
	child.copyNativePreferences(s)
	s.mouse.reset()
	s.stopRumble()
	m.active.Store(child)
	m.failures, m.retired = 0, false
	child.promotedDirect.Store(true)
	child.sendCurrentPrefs()
	child.sendControlUnchecked(map[string]any{"type": "display.list"})
	m.render = time.AfterFunc(nativeRenderTimeout, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.active.Load() == child && m.render != nil {
			m.render = nil
			child.cancel()
		}
	})
}

func (s *Session) confirmNativeDirect(child *Session) bool {
	m := s.handover
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active.Load() != child || child.ctx.Err() != nil {
		return false
	}
	if m.render == nil {
		return true
	}
	m.render.Stop()
	m.render = nil
	if child.getMode() == "quic" {
		// The relay's codec only constrains the first decodable frame.
		// Later FPS/quality changes must use the original preference.
		child.prefsMu.Lock()
		initial := child.probeCodec
		child.probeCodec = ""
		child.prefsMu.Unlock()
		if initial == "h264" && !s.preferH264.Load() && !child.chroma444.Load() {
			child.preferH264.Store(false)
			want := strings.TrimSpace(s.cfg.Codec)
			if want == "" {
				want = "auto"
			}
			go child.RequestCodec(want)
		}
	}
	original := s.attempt.Load()
	m.warm = time.AfterFunc(nativeWarmRelay, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.active.Load() == child {
			if child.getMode() == "p2p" && (!child.ctrlOpen.Load() || !child.inputOpen.Load()) {
				child.cancel()
				return
			}
			m.retired = true
			s.sendSignaling(signalingMsg{Type: "rtc.hangup", To: s.cfg.DeviceID, SessionID: original.id})
			s.reconnectAttempt(original, "")
		}
	})
	return true
}

func (s *Session) directReady() bool {
	if s.hidden.Load() || !s.connected.Load() || s.ctx.Err() != nil {
		return false
	}
	if s.getMode() == "quic" {
		return true
	}
	if !s.inputOpen.Load() || !s.ctrlOpen.Load() {
		return false
	}
	s.pcMu.Lock()
	pc := s.pc
	s.pcMu.Unlock()
	if pc == nil || pc.SCTP() == nil || pc.SCTP().Transport() == nil || pc.SCTP().Transport().ICETransport() == nil {
		return false
	}
	pair, err := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
	return err == nil && pair != nil && pair.Local != nil && pair.Remote != nil &&
		pair.Local.Typ != webrtc.ICECandidateTypeRelay && pair.Remote.Typ != webrtc.ICECandidateTypeRelay
}

func (s *Session) completeNativeDirect(child *Session, stopReason error) {
	m := s.handover
	m.mu.Lock()
	if m.trial != child {
		m.mu.Unlock()
		return
	}
	if m.warm != nil {
		m.warm.Stop()
		m.warm = nil
	}
	if m.render != nil {
		m.render.Stop()
		m.render = nil
	}
	hostDisconnected := false
	if m.active.Load() == child {
		s.copyNativePreferences(child)
		closing := s.ctx.Err() != nil
		hostDisconnected = !closing && stopReason == errHostDisconnected
		// Queue the standby exit on the ordered relay before routing any
		// new input to it. The host ignores input while in standby.
		resumed := !closing && !hostDisconnected && !m.retired &&
			s.sendControlUnchecked(map[string]any{"type": "stream.standby", "standby": false})
		s.resumeNativeRoute(child, resumed)
		switch {
		case hostDisconnected:
			s.cancel()
			s.reconnectAttempt(s.attempt.Load(), "")
		case resumed:
			s.attempt.Load().watch.expectFrame(time.Now())
			s.sendVisibility()
			s.sendCurrentPrefs()
			s.RequestKeyframe()
		case !closing:
			if child.attempt.Load().codecRetry.Load() {
				s.attempt.Load().codecRetry.Store(true)
			}
			s.retryViaRelay.Store(true)
			s.reconnectAttempt(s.attempt.Load(), "")
		}
	}
	m.failures++
	m.lastTry = time.Now() // Start backoff at the end of a failed or dropped connection.
	m.trial = nil
	close(m.done)
	m.mu.Unlock()
	child.Close()
	if hostDisconnected && m.original.OnError != nil {
		m.original.OnError(Localized("被控端已断开连接", "The remote device ended the session"))
	}
}

// Mobile and Linux can be event driven. A held button may not generate
// another event after returning to the relay, so replay its last report with
// the relay's sequence before accepting new input. Caller holds handover.mu.
func (s *Session) resumeNativeRoute(child *Session, resumed bool) {
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	child.inputPolicyMu.Lock()
	defer child.inputPolicyMu.Unlock()
	s.mouse.reset()
	child.mouse.reset()
	child.stopRumble()
	s.handover.active.Store(nil)
	if !resumed {
		return
	}
	// Both routes control the same keyboard and pointer. Keep ownership of
	// outstanding releases without repeating the original key-down or click.
	s.heldKeys, child.heldKeys = child.heldKeys, nil
	s.heldButtons, child.heldButtons = child.heldButtons, nil
	if s.viewOnly.Load() || s.hidden.Load() {
		s.releaseInputLocked()
		return
	}
	for index, report := range child.gamepads {
		if child.inputGamepads&(1<<index) != 0 && report.seq != 0 {
			s.inputGamepads |= 1 << index
			s.sendGamepadLocked(report.state)
		}
	}
}

func (s *Session) copyNativePreferences(source *Session) {
	source.prefsMu.Lock()
	quality, fps := source.ceilingQuality, source.fpsCap
	source.prefsMu.Unlock()
	s.prefsMu.Lock()
	s.quality, s.ceilingQuality, s.fpsCap = quality, quality, fps
	s.prefsMu.Unlock()
	s.fixedShare.Store(source.fixedShare.Load())
	s.viewOnly.Store(source.viewOnly.Load() || s.fixedShare.Load())
	if s.candidateFor != "" {
		s.hidden.Store(source.hidden.Load())
	} else if source.codecRejected.Load() && source.preferH264.Load() {
		// A real decoder fallback survives a route change. The temporary
		// H.264 constraint of a secondary probe does not.
		s.preferH264.Store(true)
	}
	s.clipboardMode.Store(source.clipboardMode.Load())
	s.cmdCtrlSwap.Store(source.cmdCtrlSwap.Load())
	s.chroma444.Store(source.chroma444.Load())
	s.remoteCursor.Store(source.remoteCursor.Load())
	s.audio.set(source.audio.on())
	s.privacyMode.Store(source.privacyMode.Load())
}

func (s *Session) waitNativeDirect() {
	if m := s.handover; m != nil {
		m.mu.Lock()
		done := m.done
		active := m.active.Load() != nil
		m.mu.Unlock()
		if active {
			select {
			case <-done:
			case <-s.ctx.Done():
			}
		}
	}
}
