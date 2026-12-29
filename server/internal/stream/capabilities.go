package stream

// StreamProtocolVersion is incremented when optional transport or recovery
// capabilities are added. Legacy peers omit protocol_version (0) and remain
// on the baseline path.
const StreamProtocolVersion = 2

// StreamCapabilities advertises optional transport, recovery, and hardware
// decode features supported by an endpoint (desktop host/viewer, Web, or
// Android viewer/screen-share host).
type StreamCapabilities struct {
	ProtocolVersion int  `json:"protocol_version,omitempty"`
	PerFrameQUIC    bool `json:"per_frame_quic,omitempty"`
	IntraRefresh    bool `json:"intra_refresh,omitempty"`
	RFI             bool `json:"rfi,omitempty"`
	VideoFEC        bool `json:"video_fec,omitempty"`
	Chroma444Decode bool `json:"chroma_444_decode,omitempty"`
	HDR10Decode     bool `json:"hdr10_decode,omitempty"`
}

// NegotiateCapabilities intersects local and remote capabilities.
// Optional capabilities were introduced in v2. Older peers use the baseline
// even if the message contains capability flags.
func NegotiateCapabilities(local, remote StreamCapabilities) StreamCapabilities {
	ver := min(local.ProtocolVersion, remote.ProtocolVersion)
	if ver < 2 {
		return StreamCapabilities{}
	}
	return StreamCapabilities{
		ProtocolVersion: ver,
		PerFrameQUIC:    local.PerFrameQUIC && remote.PerFrameQUIC,
		IntraRefresh:    local.IntraRefresh && remote.IntraRefresh,
		RFI:             local.RFI && remote.RFI,
		VideoFEC:        local.VideoFEC && remote.VideoFEC,
		Chroma444Decode: local.Chroma444Decode && remote.Chroma444Decode,
		HDR10Decode:     local.HDR10Decode && remote.HDR10Decode,
	}
}
