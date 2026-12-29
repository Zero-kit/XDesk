package viewer

import (
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/pion/webrtc/v4"
	"xdesk/server/internal/stream"
)

func (s *Session) preferredCodec() string {
	s.prefsMu.Lock()
	codec := s.cfg.Codec
	if s.probeCodec != "" {
		codec = s.probeCodec
	}
	s.prefsMu.Unlock()
	return s.allowedCodec(codec)
}

func (s *Session) allowedCodec(codec string) string {
	if s.fixedShare.Load() {
		return "auto" // offer every supported decoder to the shared encoder
	}
	if s.preferH264.Load() || s.chroma444.Load() {
		return "h264"
	}
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "h264":
		return "h264"
	case "hevc", "h265":
		if s.cfg.DisableHEVC {
			return "h264"
		}
		return "h265"
	case "av1":
		if s.av1.failure.Load() != 0 {
			return s.av1FallbackCodec()
		}
		if s.av1.available.Load() {
			return "av1"
		}
	}
	return "auto"
}

type videoProfile struct {
	codec            string
	hdr10, chroma444 bool
}

// WS and QUIC can change format in-band. Resolve the same preferences for
// initial signaling, live changes and validating a pending direct handover.
func (s *Session) variableVideoProfile(codec string) videoProfile {
	hdr := s.cfg.HDR10 && !s.remoteCursor.Load() && !s.ViewOnly()
	if codec == "auto" {
		switch {
		case hdr:
			// Hold HEVC steady if only the display range changed.
			codec = "h265"
		case s.av1.available.Load() && s.autoAV1Candidate():
			codec = "av1"
		case s.cfg.DisableHEVC:
			codec = "h264"
		case s.av1.available.Load() && (s.av1.failure.Load() != 0 || s.av1.overload.Load() != nil):
			codec = s.av1FallbackCodec()
		}
	}
	return videoProfile{
		codec:     codec,
		hdr10:     hdr && codec == "h265" && !s.hdr10Rejected.Load(),
		chroma444: s.chroma444.Load() && codec == "h264",
	}
}

func (s *Session) addCodecPrefs(fields map[string]any, codec, mode string) {
	if mode == "ws-relay" || mode == "quic" {
		profile := s.variableVideoProfile(codec)
		codec = profile.codec
		if s.automaticAV1Request(codec) {
			fields["auto_av1"] = true
		}
		fields["hdr10"] = profile.hdr10
		fields["chroma_444"] = profile.chroma444
	} else {
		fields["chroma_444"] = s.chroma444.Load() && codec == "h264"
	}
	fields["codec"] = codec
	fields["ws_hevc"] = !s.cfg.DisableHEVC && codec != "h264"
}

// Resolve automatic AV1 before the SDP offer, including TURN sessions that
// have no previous relay frame. Keep any explicit handover codec intact.
// A fixed mobile source selects its own codec from the offered decoders.
func (s *Session) rtcOfferCodec() string {
	if s.fixedShare.Load() {
		return "auto"
	}
	return s.variableVideoProfile(s.preferredCodec()).codec
}

// Pion registers AV1, VP8 and VP9 by default. Advertise only formats the
// current viewer can decode, together with their matching RTX payloads.
func (s *Session) rtcVideoCodecs(available []webrtc.RTPCodecParameters) []webrtc.RTPCodecParameters {
	codec := s.preferredCodec()
	s.prefsMu.Lock()
	blocked := s.av1.blocked(s.fpsCap) != 0 && s.usesAutomaticCodec()
	s.prefsMu.Unlock()
	allowed := make(map[webrtc.PayloadType]bool)
	result := make([]webrtc.RTPCodecParameters, 0, len(available))
	for _, c := range available {
		switch c.MimeType {
		case webrtc.MimeTypeH264:
		case webrtc.MimeTypeH265:
			if codec == "h264" || s.cfg.DisableHEVC {
				continue
			}
		case webrtc.MimeTypeAV1:
			if !s.av1.available.Load() || s.av1.failure.Load() != 0 || codec == "h264" || codec == "h265" ||
				blocked {
				continue
			}
		case webrtc.MimeTypeRTX:
			result = append(result, c)
			continue
		default:
			continue
		}
		allowed[c.PayloadType] = true
		result = append(result, c)
	}
	return slices.DeleteFunc(result, func(c webrtc.RTPCodecParameters) bool {
		if c.MimeType != webrtc.MimeTypeRTX {
			return false
		}
		apt, ok := rtxAssociatedPayloadType(c.SDPFmtpLine)
		return !ok || !allowed[apt]
	})
}

func rtxAssociatedPayloadType(fmtp string) (webrtc.PayloadType, bool) {
	var apt webrtc.PayloadType
	found := false
	for param := range strings.SplitSeq(fmtp, ";") {
		key, value, hasValue := strings.Cut(param, "=")
		if !strings.EqualFold(strings.TrimSpace(key), "apt") {
			continue
		}
		pt, err := strconv.ParseUint(strings.TrimSpace(value), 10, 7)
		if found || !hasValue || err != nil {
			return 0, false
		}
		apt, found = webrtc.PayloadType(pt), true
	}
	return apt, found
}

func decoderReady(data []byte, codec string) bool {
	if codec == "AV1" {
		return stream.AV1DecoderReady(data)
	}
	return stream.DecoderAccessUnitReady(data, codec == "H.265")
}

func (s *Session) deliverVideo(frame []byte, codec string, hdr10 bool) {
	if codec == "AV1" && !s.av1.available.Load() {
		if !s.codecRejected.Swap(true) {
			s.decoderUnavailable()
		}
		return
	}
	s.hdr10Active.Store(hdr10 && codec == "H.265")
	if s.handover == nil && s.candidateFor == "" {
		s.notifyHDR10(s.hdr10Active.Load(), s.cb.OnHDR10)
	}
	if s.cb.OnVideoFrame != nil {
		s.cb.OnVideoFrame(frame, codec)
	}
}

func (s *Session) notifyHDR10(active bool, cb func(bool)) {
	if cb != nil && s.hdr10Notified.Swap(active) != active {
		cb(active)
	}
}

// A failed Main10 output says nothing about the 8-bit HEVC path. Keep
// that codec and stop requesting HDR across reconnects and warm handovers.
// A new viewer will probe its own display again.
func (s *Session) rejectHDR10(owner *attempt) {
	active := s.routed()
	if !active.live(owner) || !owner.sdrRequest.CompareAndSwap(false, true) {
		return
	}
	if !s.hdr10Rejected.Swap(true) {
		log.Printf("[viewer] HDR10 output unavailable, requesting HEVC SDR")
	}
	// Never wait on the control writer from the render thread.
	go func() {
		if s.routed() != active || !active.live(owner) {
			// A relay can be reactivated after a failed direct probe.
			owner.sdrRequest.Store(false)
			return
		}
		active.RequestCodec("h265")
	}()
}

const (
	presentedSDR uint32 = iota + 1
	presentedHDR10
)

func (s *Session) presentedWithHDR10(owner *attempt, codec string, hdr10 bool) {
	if !s.live(owner) || !s.gotFirstFrame.Load() {
		return
	}
	var output uint32
	if codec == "H.265" {
		output = presentedSDR
		if hdr10 {
			output = presentedHDR10
		}
	}
	owner.outputRange.Store(output)
	s.presentedFor(owner)
}

func (s *Session) presentedCodecLabel(codec string) string {
	if a := s.attempt.Load(); a != nil && codec == "H.265" {
		switch a.outputRange.Load() {
		case presentedHDR10:
			return "H.265 · HDR10"
		case presentedSDR:
			return "H.265 · SDR"
		}
	}
	return codec
}

// Restart a codec-locked RTC track once, without the three-second
// network-error backoff. Never expedite a later transport failure.
func (s *Session) renegotiateVideo() {
	if a := s.attempt.Load(); a != nil && a.codecRetry.CompareAndSwap(false, true) {
		go s.reconnectAttempt(a, Localized("正在切换视频编码…", "Switching video codec…"))
	}
}

func (s *Session) decoderUnavailable() {
	if s.fixedScreenShare() {
		msg := Localized("无法解码共享画面，请在共享端选择 H.264。", "Cannot decode this screen share. Select H.264 on the sharing device.")
		if s.cb.OnError != nil {
			s.cb.OnError(msg)
		} else if s.cb.OnStatus != nil {
			s.cb.OnStatus(msg)
		}
		// The shared encoder cannot renegotiate. End the stream instead
		// of reconnecting to the identical, undecodable video forever.
		go s.Close()
		return
	}
	if !s.preferH264.Load() {
		s.PreferH264()
	}
}
