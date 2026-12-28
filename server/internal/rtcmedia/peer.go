package rtcmedia

import (
	"github.com/pion/interceptor"
	"github.com/pion/webrtc/v4"

	"xdesk/server/internal/stream"
)

// NewHostPeer applies the same ICE address filter and multiplexing settings to
// desktop capture and mobile sharing. Callers can provide their own network or
// bitrate interceptors.
func NewHostPeer(engine *webrtc.MediaEngine, settings webrtc.SettingEngine, registry *interceptor.Registry, servers []webrtc.ICEServer) (*webrtc.PeerConnection, error) {
	settings.SetIPFilter(stream.AllowICEIP)
	options := []func(*webrtc.API){webrtc.WithMediaEngine(engine), webrtc.WithSettingEngine(settings)}
	if registry != nil {
		options = append(options, webrtc.WithInterceptorRegistry(registry))
	}
	return webrtc.NewAPI(options...).NewPeerConnection(webrtc.Configuration{
		ICEServers:    servers,
		BundlePolicy:  webrtc.BundlePolicyMaxBundle,
		RTCPMuxPolicy: webrtc.RTCPMuxPolicyRequire,
	})
}
