package viewer

import (
	"context"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"

	"xdesk/server/internal/viewer/decoder"
)

const (
	nativeProbeTimeout  = 12 * time.Second
	nativeProbeMedia    = 2500 * time.Millisecond
	nativeRenderTimeout = 2 * time.Second
	nativeWarmStall     = 1500 * time.Millisecond
	nativeWarmRelay     = 6 * time.Second
	nativeMaxBackoff    = 4
)

// nativeHandover keeps signaling and packet ownership on each connection. The
// desktop UI and mobile bindings continue to address the original Session.
type nativeHandover struct {
	original         Callbacks
	active           atomic.Pointer[Session]
	mu               sync.Mutex
	frameMu          sync.Mutex
	trial            *Session
	profile          relayProfile
	done             chan struct{}
	media            *time.Timer
	warm             *time.Timer
	render           *time.Timer
	retired          bool
	lastTry          time.Time
	failures         int
	deferred         string
	lastWait         string
	waitLogAt        time.Time
	displayRequestAt time.Time
	delay            handoverDelay
}

// Both sides can change while the probe is dialing. The current wire
// format alone cannot detect a new preference still waiting for its IDR.
type relayProfile struct {
	codec   string
	hdr10   bool
	request videoProfile
}

func (s *Session) relayProfile() relayProfile {
	s.modeMu.RLock()
	codec := s.activeCodec
	s.modeMu.RUnlock()
	return relayProfile{codec, s.hdr10Active.Load(), s.variableVideoProfile(s.preferredCodec())}
}

// Compare the active relay with the promoted connection during the existing
// warm window. A later ping on standby can veto a return, never lower the
// baseline: an idle socket does not carry the video load.
type handoverDelay struct {
	relayMS int64
	last    time.Time
	recheck time.Time
	slow    int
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

func (s *Session) nativeProbeBlock() string {
	// Blackout and mute belong to the host, not to an individual transport.
	// Only an outstanding request needs the original control channel.
	switch {
	case s.hidden.Load():
		return "hidden"
	case !s.connected.Load() || !s.gotFirstFrame.Load():
		return "awaiting-relay"
	case s.fixedShare.Load():
		return "fixed-share"
	case s.displayOperation.Load() != nil:
		return "display-operation"
	case s.privacyPending.Load() != nil:
		return "privacy-pending"
	}
	if pref := s.preferredTransport(); pref != "" && pref != "auto" {
		return "manual-route"
	}
	if !s.mainDisplay.Load() {
		if !s.activeDisplayKnown.Load() {
			return "awaiting-display"
		}
		return "secondary-or-managed-display"
	}
	return ""
}

func (s *Session) nativeCanProbe() bool { return s.nativeProbeBlock() == "" }

func (s *Session) nativeHandoverBlock() string {
	if reason := s.nativeProbeBlock(); reason != "" {
		return reason
	}
	if s.upload.Load() != nil {
		return "file-transfer"
	}
	s.fileClipboardMu.Lock()
	filesBusy := s.fileClipboard != nil && s.fileClipboard.Busy()
	s.fileClipboardMu.Unlock()
	if filesBusy {
		return "clipboard-transfer"
	}
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	if len(s.heldKeys) != 0 || len(s.heldButtons) != 0 || s.inputGamepads != 0 {
		return "input-held"
	}
	return ""
}

func (s *Session) nativeHandoverIdle() bool { return s.nativeHandoverBlock() == "" }

func (m *nativeHandover) retryAfter() time.Duration {
	if m.failures == 0 {
		return 5 * time.Second
	}
	return 8 * time.Second << min(m.failures-1, nativeMaxBackoff)
}

func (s *Session) probeNativeDirect(now time.Time) {
	m := s.handover
	if m == nil || s.routed() != s || s.getMode() != "ws-relay" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trial != nil || s.ctx.Err() != nil {
		return
	}
	if !m.lastTry.IsZero() && now.Sub(m.lastTry) < m.retryAfter() {
		return
	}
	s.modeMu.RLock()
	since := s.wsRelaySince
	s.modeMu.RUnlock()
	profile := s.relayProfile()
	transportCodec := profile.codec
	if since.IsZero() || now.Sub(since) < time.Second || (!strings.EqualFold(transportCodec, "H.264") && !strings.EqualFold(transportCodec, "H.265") && !strings.EqualFold(transportCodec, "AV1")) {
		return
	}
	originalAttempt := s.attempt.Load()
	if reason := s.nativeHandoverBlock(); reason != "" {
		if m.lastWait != reason && now.Sub(m.waitLogAt) >= 5*time.Second {
			log.Printf("[transport] session=%s direct probe deferred, reason=%s", originalAttempt.id, reason)
			m.lastWait, m.waitLogAt = reason, now
		}
		// The initial snapshot may have been missing or incomplete. Never
		// assume primary, and leave known secondary displays alone.
		if reason == "awaiting-display" && now.Sub(m.displayRequestAt) >= 15*time.Second {
			m.displayRequestAt = now
			s.sendControlUnchecked(map[string]any{"type": "display.list"})
		}
		return
	}
	m.lastTry, m.lastWait, m.deferred = now, "", ""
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
	// Buffer an intact prefix while QUIC binding or the SCTP channels catch up.
	// The candidate reader keeps draining media while the relay stays live.
	ready := make(chan struct{})
	pending := decoder.New[*attempt](4)
	var pendingMu sync.Mutex
	var forwardDirect atomic.Bool
	callbacks := gatedCallbacks(func() bool { return m.active.Load() == child }, m.original)
	callbacks.OnVideoPresented = func() {
		if s.confirmNativeDirect(child) && m.original.OnVideoPresented != nil {
			m.original.OnVideoPresented()
		}
	}
	forwardFrame := func(data []byte, codec string, hdr10 bool) {
		if m.active.Load() != child {
			if child.ctx.Err() != nil {
				return
			}
			if reason := s.nativeHandoverBlock(); reason != "" {
				m.mu.Lock()
				if m.trial == child && m.active.Load() != child {
					m.deferred = reason
					child.cancel()
				}
				m.mu.Unlock()
				return
			}
			// Checking the selected ICE pair can wait on the network task
			// loop. Never hold the live relay's frame lock while doing so.
			if hdr10 != profile.hdr10 || !strings.EqualFold(codec, transportCodec) || !decoder.Ready(data, codec) || !child.directReady() {
				return
			}
		}
		m.frameMu.Lock()
		defer m.frameMu.Unlock()
		if m.active.Load() != child {
			s.promoteNativeDirect(originalAttempt, child)
		}
		if m.active.Load() == child && m.original.OnVideoFrame != nil {
			s.notifyHDR10(hdr10, m.original.OnHDR10)
			m.original.OnVideoFrame(data, codec)
			if !s.cfg.WaitForPresentation {
				child.presented()
			}
		}
	}
	callbacks.OnVideoFrame = func(data []byte, codec string) {
		if !forwardDirect.Load() {
			pendingMu.Lock()
			if !forwardDirect.Load() {
				child.enqueueVideo(&pending, data, codec, child.hdr10Active.Load())
				pendingMu.Unlock()
				return
			}
			pendingMu.Unlock()
		}
		forwardFrame(data, codec, child.hdr10Active.Load())
	}
	child = NewSession(cfg, callbacks)
	child.mediaBytes = s.mediaBytes
	child.hdr10Rejected = s.hdr10Rejected
	child.av1 = s.av1
	child.probeHDR10 = profile.hdr10 && !s.hdr10Rejected.Load()
	child.remoteCursor.Store(s.remoteCursor.Load())
	child.candidateFor = originalAttempt.id
	child.probeReady = sync.OnceFunc(func() {
		log.Printf("[transport] session=%s candidate=%s channels ready via %s, awaiting video handover", originalAttempt.id, child.attempt.Load().id, child.getMode())
		close(ready)
	})
	child.probeCodec = strings.ReplaceAll(strings.ToLower(transportCodec), ".", "")
	// probeCodec is temporary. Only a user choice or a real decoder
	// rejection may constrain future frames after 4:4:4 is turned off.
	child.preferH264.Store(s.preferH264.Load())
	child.ctx, child.cancel = context.WithCancel(s.ctx)
	m.trial, m.done, m.profile = child, make(chan struct{}), profile
	log.Printf("[transport] session=%s probing direct route from relay, candidate=%s codec=%s", originalAttempt.id, child.attempt.Load().id, transportCodec)
	go func() {
		var frame decoder.Frame[*attempt]
		select {
		case <-child.ctx.Done():
			return
		case frame = <-pending.Frames():
		}
		m.mu.Lock()
		if m.trial != child || child.ctx.Err() != nil {
			m.mu.Unlock()
			return
		}
		m.media = time.AfterFunc(nativeProbeMedia, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.trial == child && m.active.Load() != child {
				child.cancel()
			}
		})
		m.mu.Unlock()
		select {
		case <-ready:
		case <-child.ctx.Done():
			return
		}
		for child.ctx.Err() == nil {
			forwardFrame(frame.Data, frame.Codec, frame.HDR10)
			pendingMu.Lock()
			// Hand delivery back to the reader once the bounded queue is
			// drained. A delta dropped during the probe still needs an IDR.
			if m.active.Load() == child && len(pending.Frames()) == 0 && !pending.WaitingForKey() {
				forwardDirect.Store(true)
				pendingMu.Unlock()
				return
			}
			if m.active.Load() == child && pending.WaitingForKey() {
				child.requestDecoderKeyframe()
			}
			pendingMu.Unlock()
			select {
			case <-child.ctx.Done():
				return
			case frame = <-pending.Frames():
			}
		}
	}()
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
		s.completeNativeDirect(child, err)
	}()
}

func (s *Session) promoteNativeDirect(original *attempt, child *Session) {
	m := s.handover
	if !s.nativeHandoverIdle() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// SetPrivacyBlackout also takes m.mu. A request could have started
	// between the idle check and our acquisition of the route lock.
	if m.trial != child || m.active.Load() != nil || s.upload.Load() != nil || !s.nativeCanProbe() ||
		!s.live(original) || child.ctx.Err() != nil || s.getMode() != "ws-relay" {
		return
	}
	if m.profile != s.relayProfile() {
		m.deferred = "stream-profile-changed"
		child.cancel()
		return
	}
	if m.profile.hdr10 != child.hdr10Active.Load() || m.profile.request.chroma444 != child.chroma444.Load() {
		log.Printf("[transport] session=%s retaining relay, direct range or chroma differs", original.id)
		child.cancel()
		return
	}
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	if len(s.heldKeys) != 0 || len(s.heldButtons) != 0 || s.inputGamepads != 0 || s.hidden.Load() {
		return
	}
	m.delay = handoverDelay{relayMS: -1}
	s.modeMu.RLock()
	if s.lastPongAt.After(s.wsRelaySince) {
		m.delay.relayMS = s.recentRTT(time.Now())
	}
	s.modeMu.RUnlock()
	if !s.sendControlUnchecked(map[string]any{"type": "stream.standby", "standby": true}) {
		child.cancel()
		return
	}
	if !child.sendControlUnchecked(map[string]any{"type": "stream.promote"}) {
		child.cancel()
		if !s.sendControlUnchecked(map[string]any{"type": "stream.standby", "standby": false}) {
			s.reconnectAttempt(original, "")
		}
		return
	}
	s.stopFileClipboard()
	// Publish the new route only after applying user changes made while
	// dialing. In particular no input may escape during a view-only switch.
	child.copyNativePreferences(s)
	s.mouse.Reset()
	s.stopRumble()
	original.videoEpoch.Add(1)
	m.active.Store(child)
	m.retired = false
	if m.media != nil {
		m.media.Stop()
		m.media = nil
	}
	child.promotedDirect.Store(true)
	child.sendCurrentPrefs()
	child.sendControlUnchecked(map[string]any{"type": "display.list"})
	m.render = time.AfterFunc(nativeRenderTimeout, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.active.Load() == child && m.render != nil {
			m.render = nil
			log.Printf("[transport] session=%s direct first presentation timed out", original.id)
			child.cancel()
		}
	})
}

// The original session continues ticking during the observation period.
// Use its clock even when a blocked direct writer cannot send telemetry.
func (s *Session) checkWarmDirect(child *Session, now time.Time) {
	m := s.handover
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active.Load() != child || m.warm == nil || child.hidden.Load() || child.ctx.Err() != nil {
		return
	}
	if child.attempt.Load().watch.decoderStalled(now, nativeWarmStall) {
		log.Printf("[transport] session=%s direct video stalled during handover", child.candidateFor)
		child.cancel()
		return
	}
	s.checkWarmDelay(child, now)
}

// Caller holds handover.mu. Never delay the first frame or act on a single
// slow pong during handshake. Only switch back if the old path is still live
// and the new one is both materially and proportionally slower.
func (s *Session) checkWarmDelay(child *Session, now time.Time) {
	m := s.handover
	d := &m.delay
	if d.relayMS < 0 || d.last.IsZero() {
		return
	}
	previous := d.last
	child.modeMu.RLock()
	directMS := child.nextRTT(now, &d.last)
	child.modeMu.RUnlock()
	if directMS < 0 {
		return
	}
	if now.Sub(d.last) > 1500*time.Millisecond {
		d.slow = 0
		return
	}
	if d.last.Sub(previous) > 2*time.Second {
		d.slow = 0
	}
	if directMS < d.relayMS+max(25, d.relayMS/2) {
		d.slow = 0
		return
	}
	d.slow++
	if d.slow == 2 {
		d.recheck = s.pingTransport()
		return
	}
	if d.slow < 3 || d.recheck.IsZero() {
		return
	}
	s.modeMu.RLock()
	relayMS := s.recentRTT(now)
	confirmed := s.lastPongAt.After(d.recheck) && relayMS >= 0
	s.modeMu.RUnlock()
	if !confirmed || directMS < relayMS+max(25, relayMS/2) || !s.nativeCanProbe() || !child.nativeHandoverIdle() {
		return
	}
	// Use the longest existing retry interval. A reachable but persistently
	// slower route must not keep pulling a healthy session away from WS.
	m.failures = max(m.failures, nativeMaxBackoff)
	log.Printf("[transport] session=%s slower %s path, relay_ms=%d standby_ms=%d direct_ms=%d samples=%d, resuming WS", child.candidateFor, child.getMode(), d.relayMS, relayMS, directMS, d.slow)
	child.cancel()
}

// The probe codec only constrains the first decodable frame. A quality
// change can arrive after promotion but before the renderer confirms it.
func (s *Session) releaseProbeCodec(relayPrefersAVC bool) bool {
	s.prefsMu.Lock()
	initial := s.probeCodec
	s.probeCodec = ""
	s.prefsMu.Unlock()
	if initial == "h264" && !s.codecRejected.Load() {
		s.preferH264.Store(relayPrefersAVC)
	}
	want := s.variableVideoProfile(s.preferredCodec()).codec
	// Auto already uses HEVC when eligible. Avoid reopening that encoder
	// simply to replace an explicit HEVC preference with auto.
	return initial != "" && initial != want && !(initial == "h265" && want == "auto")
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
	if child.getMode() == "quic" && child.releaseProbeCodec(s.preferH264.Load()) {
		// Never wait on a QUIC write from a renderer callback. Check the
		// route again and read current prefs, not those from the probe.
		go func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.active.Load() == child && child.ctx.Err() == nil {
				child.RequestCodec(child.preferredCodec())
			}
		}()
	}
	original := s.attempt.Load()
	m.delay.last = time.Now()
	log.Printf("[transport] session=%s direct frame presented via %s relay_ms=%d", original.id, child.getMode(), m.delay.relayMS)
	m.warm = time.AfterFunc(nativeWarmRelay, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.active.Load() == child && child.ctx.Err() == nil {
			m.warm = nil
			if (child.getMode() == "p2p" && (!child.ctrlOpen.Load() || !child.inputOpen.Load())) ||
				(!child.hidden.Load() && child.attempt.Load().watch.decoderStalled(time.Now(), nativeWarmStall)) {
				child.cancel()
				return
			}
			// A brief promotion followed by a stall is still a failed probe.
			// Reset backoff only after the route survives the warm period.
			m.failures = 0
			m.retired = true
			child.modeMu.RLock()
			mode, directMS := child.transportMode, child.recentRTT(time.Now())
			fps, kbps := child.lastFPS, child.lastBitrateKbps
			child.modeMu.RUnlock()
			log.Printf("[transport] session=%s kept %s relay_ms=%d direct_ms=%d received_fps=%d kbps=%d drops=%d",
				original.id, mode, m.delay.relayMS, directMS, fps, kbps, child.droppedFrames.Load())
			s.sendSignaling(signalingMsg{
				Type: "rtc.hangup", To: s.cfg.DeviceID, SessionID: original.id,
				SuccessorSessionID: child.attempt.Load().id,
			})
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
	// Frame callbacks look up the decoder owner while enqueuing the frame.
	// Finish any in-flight callback before publishing the relay as active,
	// using the same lock order as promotion. Do not hold the frame lock
	// during the relay's preference writes or the direct socket shutdown.
	m.frameMu.Lock()
	m.mu.Lock()
	if m.trial != child {
		m.mu.Unlock()
		m.frameMu.Unlock()
		return
	}
	if m.media != nil {
		m.media.Stop()
		m.media = nil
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
	original := s.attempt.Load()
	reconnecting := original != nil && original.userReconnect.Load()
	if m.active.Load() == child {
		s.copyNativePreferences(child)
		closing := s.ctx.Err() != nil
		hostDisconnected = !closing && stopReason == errHostDisconnected
		// Queue the standby exit on the ordered relay before routing any
		// new input to it. The host ignores input while in standby.
		resumed := !closing && !reconnecting && !hostDisconnected && !m.retired &&
			s.sendControlUnchecked(map[string]any{"type": "stream.standby", "standby": false})
		s.resumeNativeRoute(child, resumed)
		m.frameMu.Unlock()
		switch {
		case hostDisconnected:
			s.cancel()
			s.reconnectAttempt(s.attempt.Load(), "")
		case resumed:
			log.Printf("[transport] session=%s resumed warm relay", child.candidateFor)
			s.attempt.Load().watch.expectFrame(time.Now())
			s.sendVisibility()
			s.sendCurrentPrefs()
			s.RequestKeyframe()
		case !closing && !reconnecting:
			previous := s.attempt.Load()
			previous.switchRoute.Store(true)
			s.retryViaRelay.Store(true)
			log.Printf("[transport] session=%s direct path lost, opening replacement relay", child.candidateFor)
			s.reconnectAttempt(previous, "")
		}
	} else {
		m.frameMu.Unlock()
	}
	if m.deferred != "" || reconnecting {
		// A typing or file-transfer interruption is not a failed route.
		// Exponential backoff here would pin busy users to WS for minutes.
		m.failures = 0
	} else {
		m.failures++
	}
	if !child.promotedDirect.Load() && s.ctx.Err() == nil {
		reason := m.deferred
		if reason == "" {
			switch {
			case !child.connected.Load():
				reason = "transport-not-connected"
			case !child.gotFirstFrame.Load():
				reason = "no-media"
			case child.getMode() == "p2p" && (!child.inputOpen.Load() || !child.ctrlOpen.Load()):
				reason = "data-channels-not-ready"
			default:
				reason = "no-usable-direct-keyframe"
			}
		}
		log.Printf("[transport] session=%s direct probe stopped, route=%s reason=%s retry=%s", child.candidateFor, child.getMode(), reason, m.retryAfter())
	}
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
	s.mouse.Reset()
	child.mouse.Reset()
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
	s.audio.Set(source.audio.On())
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
