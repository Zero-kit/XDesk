package viewer

import (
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
		return "h265"
	case "av1":
		if s.cfg.AV1 {
			return "av1"
		}
	}
	return "auto"
}

// The HDR flag only describes HEVC Main10/PQ. WebRTC uses a fixed SDR
// track, and H.264 4:4:4 must never inherit an earlier HDR preference.
func (s *Session) addCodecPrefs(fields map[string]any, codec, mode string) {
	if mode == "ws-relay" || mode == "quic" {
		hdr := s.cfg.HDR10 && !s.remoteCursor.Load() && !s.ViewOnly()
		if hdr && codec == "auto" {
			codec = "h265"
		}
		fields["hdr10"] = hdr && codec == "h265"
	}
	fields["codec"] = codec
	fields["ws_hevc"] = codec != "h264"
	fields["chroma_444"] = s.chroma444.Load() && codec == "h264"
}

// Pion registers AV1, VP8 and VP9 by default. Advertise only formats the
// current viewer can decode, together with their matching RTX payloads.
func (s *Session) rtcVideoCodecs(available []webrtc.RTPCodecParameters) []webrtc.RTPCodecParameters {
	codec := s.preferredCodec()
	allowed := make(map[string]bool)
	result := make([]webrtc.RTPCodecParameters, 0, len(available))
	for _, c := range available {
		switch c.MimeType {
		case webrtc.MimeTypeH264:
		case webrtc.MimeTypeH265:
			if codec == "h264" {
				continue
			}
		case webrtc.MimeTypeAV1:
			if !s.cfg.AV1 || codec == "h264" || codec == "h265" {
				continue
			}
		case webrtc.MimeTypeRTX:
			if !allowed[c.SDPFmtpLine] {
				continue
			}
		default:
			continue
		}
		allowed["apt="+strconv.Itoa(int(c.PayloadType))] = true
		result = append(result, c)
	}
	return result
}

func decoderReady(data []byte, codec string) bool {
	if codec == "AV1" {
		return stream.AV1DecoderReady(data)
	}
	return stream.DecoderAccessUnitReady(data, codec == "H.265")
}

func (s *Session) deliverVideo(frame []byte, codec string, hdr10 bool) {
	if codec == "AV1" && !s.cfg.AV1 {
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
