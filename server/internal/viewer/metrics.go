package viewer

import "strings"

type hostStageMetrics struct {
	encodeP50Ms, encodeP95Ms float64
	queueP50Ms, queueP95Ms   float64
	sendP50Ms, sendP95Ms     float64
	keyframeCount            uint64
	keyframeAvgKB            float64
	keyframeMaxKB            float64
}

type ViewerMetrics struct {
	MediaBytes         uint64  `json:"media_bytes"`
	TargetKbps         int     `json:"target_kbps"`
	EncoderKbps        int     `json:"encoder_kbps"`
	VideoSendKbps      int     `json:"video_send_kbps"`
	VideoLimitKbps     int     `json:"video_limit_kbps"`
	ModeID             string  `json:"mode_id"`
	Mode               string  `json:"mode"`
	RemoteIP           string  `json:"remote_ip"`
	Codec              string  `json:"codec"`
	FallbackCode       string  `json:"fallback_code,omitempty"`
	FallbackReason     string  `json:"fallback_reason,omitempty"`
	Width              int     `json:"width"`
	Height             int     `json:"height"`
	FPS                int     `json:"fps"`
	FPSCap             int     `json:"fps_cap"`
	BitrateKbps        int     `json:"bitrate_kbps"`
	RTTMs              int64   `json:"rtt_ms"`
	Dropped            int64   `json:"dropped"`
	Quality            string  `json:"quality"`
	AudioOn            bool    `json:"audio_on"`
	Pipeline           string  `json:"pipeline"`
	FPSHistory         []int   `json:"fps_history"`
	RTTHistory         []int   `json:"rtt_history"`
	HostEncodeP50Ms    float64 `json:"host_encode_p50_ms,omitempty"`
	HostEncodeP95Ms    float64 `json:"host_encode_p95_ms,omitempty"`
	HostQueueP50Ms     float64 `json:"host_queue_p50_ms,omitempty"`
	HostQueueP95Ms     float64 `json:"host_queue_p95_ms,omitempty"`
	HostSendP50Ms      float64 `json:"host_send_p50_ms,omitempty"`
	HostSendP95Ms      float64 `json:"host_send_p95_ms,omitempty"`
	DecodePresentP50Ms float64 `json:"decode_present_p50_ms,omitempty"`
	DecodePresentP95Ms float64 `json:"decode_present_p95_ms,omitempty"`
	DecodePresentP99Ms float64 `json:"decode_present_p99_ms,omitempty"`
	KeyframeCount      uint64  `json:"keyframe_count,omitempty"`
	KeyframeAvgKB      float64 `json:"keyframe_avg_kb,omitempty"`
	KeyframeMaxKB      float64 `json:"keyframe_max_kb,omitempty"`
	FreezeCount        uint64  `json:"freeze_count,omitempty"`
	FreezeTotalMs      int64   `json:"freeze_total_ms,omitempty"`
}

// Report only confirmed failures for the current settings. A successful
// HEVC frame by itself cannot tell us why the host selected that codec.
func (s *Session) videoFallback(codec, quality string, fps int) (string, string) {
	if (codec != "H.265" && codec != "H.264" && codec != "AV1") || s.chroma444.Load() {
		return "", ""
	}
	if s.cfg.AV1Unavailable && codec != "AV1" {
		return "av1_unavailable", Localized("本机 AV1 硬件解码检测未通过", "Local AV1 hardware decode check failed.")
	}
	if s.hdr10Active.Load() {
		return "", ""
	}
	if s.cfg.HDR10Unavailable {
		return "hdr_unavailable", Localized("本机 HDR10 检测未通过", "Local HDR10 capability check failed.")
	}
	if codec == "AV1" {
		return "", ""
	}
	if s.hdr10Rejected.Load() && codec == "H.265" {
		return "hdr_output", Localized("本机 HDR10 输出失败，已切换至 SDR", "HDR10 output failed. Using SDR.")
	}
	auto := s.usesAutomaticCodec() && (s.av1.constrained.Load() || AutoAV1Candidate(s.cfg.DeviceOS, quality, s.cfg.VideoLimitKbps))
	if auto {
		switch s.av1.blocked(fps) {
		case av1UnsupportedDisplay:
			return "av1_display", Localized("当前分辨率或帧率超出本机 AV1 硬解能力", "AV1 decoder size or FPS limit reached.")
		case av1HostOverloaded:
			return "av1_host_overloaded", Localized("被控端 AV1 编码持续积压", "Host AV1 encoder fell behind.")
		case av1DecoderOverloaded:
			return "av1_decoder_overloaded", Localized("本机 AV1 解码持续积压", "Local AV1 decoder fell behind.")
		}
	}
	if strings.EqualFold(strings.TrimSpace(s.cfg.Codec), "av1") || auto {
		switch s.av1.failure.Load() {
		case av1HostFallback:
			return "av1_host", Localized("被控端本次未能启用 AV1", "Host fell back from AV1.")
		case av1DecoderFailed:
			return "av1_decoder", Localized("本机 AV1 解码失败", "Local AV1 decoding failed.")
		}
	}
	return "", ""
}
