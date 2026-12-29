package viewer

import (
	"strings"
	"sync/atomic"
)

const (
	av1HostFallback uint32 = iota + 1
	av1DecoderFailed
	av1HostOverloaded
	av1DecoderOverloaded
)

// AutoAV1Candidate is the initial policy, before the viewer has a network
// sample. FPS is limited by the decoder and active display, not a preset.
func AutoAV1Candidate(deviceOS, quality string, limitKbps int) bool {
	os, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(deviceOS)), " ")
	return (os == "windows" || os == "linux") && (limitKbps > 0 || !strings.EqualFold(strings.TrimSpace(quality), "original"))
}

type av1Display struct {
	maxFPS, refresh int
}

func (d *av1Display) targetFPS(fps int) int {
	refresh := 0
	if d != nil {
		refresh = d.refresh
	}
	if fps <= 0 {
		if refresh <= 1 {
			return 60
		}
		fps = 120
	}
	if refresh > 1 {
		return min(fps, refresh)
	}
	return fps
}

type av1LoadLimit struct {
	fps    int
	reason uint32
}

// Discovery and confirmed failures are scoped to this viewer, including
// any candidate and standby connection. Config remains immutable.
type av1Capability struct {
	root        *Session
	available   atomic.Bool
	probed      atomic.Bool
	failure     atomic.Uint32
	display     atomic.Pointer[av1Display]
	overload    atomic.Pointer[av1LoadLimit]
	constrained atomic.Bool
}

func (s *Session) autoAV1Candidate() bool {
	if s.cfg.HDR10 || s.fixedShare.Load() || s.av1.failure.Load() != 0 {
		return false
	}
	s.prefsMu.Lock()
	quality, fps := s.quality, s.fpsCap
	s.prefsMu.Unlock()
	if s.av1.constrained.Load() {
		quality = "balanced"
	}
	return AutoAV1Candidate(s.cfg.DeviceOS, quality, s.cfg.VideoLimitKbps) && s.av1.blocked(fps) == 0
}

const av1UnsupportedDisplay = ^uint32(0)

func (a *av1Capability) blocked(fps int) uint32 {
	display := a.display.Load()
	target := display.targetFPS(fps)
	if display != nil && display.maxFPS != 0 && target > display.maxFPS {
		return av1UnsupportedDisplay
	}
	if limit := a.overload.Load(); limit != nil && target > limit.fps {
		return limit.reason
	}
	return 0
}

func (s *Session) usesAutomaticCodec() bool {
	pref := strings.TrimSpace(s.cfg.Codec)
	return (pref == "" || strings.EqualFold(pref, "auto")) && !s.cfg.HDR10 && !s.fixedShare.Load() &&
		!s.chroma444.Load() && !s.preferH264.Load()
}

// SetAV1Display updates hardware limits after a display change. Publishing
// the pair atomically also keeps a pending probe on the same capability view.
func (s *Session) SetAV1Display(maxFPS, refresh int) {
	active := s.routed()
	if active.av1 == nil {
		return
	}
	want := av1Display{maxFPS, refresh}
	if cur := active.av1.display.Load(); cur != nil && *cur == want {
		return
	}
	before := active.autoAV1Candidate()
	active.av1.display.Store(&want)
	active.configureMouse()
	if active.av1.root != nil && active.usesAutomaticCodec() && before != active.autoAV1Candidate() {
		active.recheckAV1(s.VideoOwner())
	}
}

// VideoDecodeFeedback reports local decoder queue loss and slow output.
// These counters never include network loss or intentionally skipped redraws.
func (s *Session) VideoDecodeFeedback(owner VideoOwner, dropped int64, lateAV1 bool) {
	if !s.ownsVideo(owner) {
		return
	}
	if dropped > 0 {
		owner.source.droppedFrames.Add(dropped)
		owner.attempt.decoderDrops.Add(dropped)
	}
	if lateAV1 {
		owner.attempt.lateAV1.Add(1)
	}
}

func (s *Session) noteAV1Overload(owner VideoOwner, reason uint32) {
	if owner.source != s || s.hidden.Load() || !s.av1.root.ownsVideo(owner) || !s.usesAutomaticCodec() || !s.autoAV1Candidate() {
		return
	}
	s.modeMu.RLock()
	codec := s.activeCodec
	s.modeMu.RUnlock()
	if codec != "AV1" {
		return
	}
	s.prefsMu.Lock()
	fps := s.av1.display.Load().targetFPS(s.fpsCap)
	s.prefsMu.Unlock()
	// Only reconsider this session's encoder at a materially lower load.
	// A repeated callback can lower the ceiling, never raise it.
	limit := &av1LoadLimit{fps: fps * 3 / 4, reason: reason}
	old := s.av1.overload.Load()
	if old != nil && old.fps <= limit.fps || !s.av1.overload.CompareAndSwap(old, limit) {
		return
	}
	s.recheckAV1(owner)
}

// Do not wait for a transport write on the renderer or metrics callback.
func (s *Session) recheckAV1(owner VideoOwner) {
	root := s.av1.root
	go func() {
		if m := root.handover; m != nil {
			m.mu.Lock()
			defer m.mu.Unlock()
		}
		if owner.source != s || !root.ownsVideo(owner) || !s.usesAutomaticCodec() || !s.gotFirstFrame.Load() {
			return
		}
		s.modeMu.RLock()
		codec, mode := s.activeCodec, s.transportMode
		s.modeMu.RUnlock()
		want := s.autoAV1Candidate()
		if mode == "p2p" {
			if codec == "AV1" && !want {
				s.renegotiateVideo()
			}
			return
		}
		if want && !s.av1.available.Load() {
			s.maybeProbeAV1(false)
			return
		}
		if (codec == "AV1") != want {
			s.RequestCodec("auto")
		}
	}()
}

// Previously ineligible sessions can enter data-saving mode mid-stream.
// Never wait for the hardware driver on a rendering or preferences thread.
// When changing quality, send the new preset and the codec together so a
// single action cannot restart capture twice. Initial prefs never wait.
func (s *Session) maybeProbeAV1(sendPreset bool) bool {
	probe, capability := s.cfg.ProbeAV1, s.av1
	if probe == nil || capability.available.Load() || capability.probed.Load() || s.cfg.AV1Unavailable ||
		!s.gotFirstFrame.Load() || s.getMode() == "p2p" ||
		s.preferredCodec() != "auto" || !s.autoAV1Candidate() {
		return false
	}
	root := capability.root
	owner := root.VideoOwner()
	if owner.source != s {
		return false
	}
	watch := &owner.attempt.watch
	watch.mu.Lock()
	presented := watch.presented
	watch.mu.Unlock()
	if !presented || !capability.probed.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		available := probe()
		if m := root.handover; m != nil {
			m.mu.Lock()
			defer m.mu.Unlock()
		}
		// The capability is local and reusable. The preference write
		// belongs only to the request and transport that triggered it.
		capability.available.Store(available)
		if !root.ownsVideo(owner) || s.getMode() == "p2p" || s.preferredCodec() != "auto" || !s.autoAV1Candidate() {
			return
		}
		if sendPreset {
			s.applyStreamPrefs("", 0, false)
		} else if available {
			s.RequestCodec("auto")
		}
	}()
	return true
}

func (s *Session) automaticAV1Request(codec string) bool {
	return codec == "av1" && !strings.EqualFold(strings.TrimSpace(s.cfg.Codec), "av1")
}

func (s *Session) av1FallbackCodec() string {
	// The Linux host has no HEVC capture path.
	os, _, _ := strings.Cut(strings.TrimSpace(s.cfg.DeviceOS), " ")
	if s.cfg.DisableHEVC || strings.EqualFold(os, "linux") {
		return "h264"
	}
	return "h265"
}

func (s *Session) rejectAV1(reason uint32) {
	if s.candidateFor != "" && !s.promotedDirect.Load() {
		// A failed secondary encoder says nothing about the live one.
		s.cancel()
		return
	}
	if !s.av1.failure.CompareAndSwap(0, reason) {
		return
	}
	if s.getMode() == "p2p" {
		s.renegotiateVideo()
	} else {
		go s.RequestCodec(s.av1FallbackCodec())
	}
}
