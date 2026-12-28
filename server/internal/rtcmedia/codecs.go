package rtcmedia

import "github.com/pion/webrtc/v4"

// RegisterHEVC leaves fmtp open so the native viewer and browsers can
// negotiate their common profile. Payload type 116 is outside Pion's default
// codec assignments. Keep the registration identical across hosts and viewers.
func RegisterHEVC(engine *webrtc.MediaEngine) error {
	return engine.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:  webrtc.MimeTypeH265,
			ClockRate: 90000,
		},
		PayloadType: 116,
	}, webrtc.RTPCodecTypeVideo)
}

// NewMediaEngine registers the codec set shared by desktop and mobile hosts.
func NewMediaEngine() *webrtc.MediaEngine {
	engine := &webrtc.MediaEngine{}
	_ = engine.RegisterDefaultCodecs()
	_ = RegisterHEVC(engine)
	return engine
}
