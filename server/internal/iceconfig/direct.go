package iceconfig

import (
	"net"
	"strings"

	"github.com/pion/stun/v3"
	"github.com/pion/webrtc/v4"
	"xdesk/server/internal/stream"
)

func discoveryURL(raw string) (string, bool) {
	// Pion also strips transport hints from STUN URLs before validation.
	address, _, _ := strings.Cut(strings.TrimSpace(raw), "?")
	uri, err := stun.ParseURI(address)
	return address, err == nil && (uri.Scheme == stun.SchemeTypeSTUN || uri.Scheme == stun.SchemeTypeSTUNS) && uri.Port > 0 && uri.Port <= 65535
}

// HasDiscovery lets a probe test availability without cloning credentials or URLs.
func HasDiscovery(servers []webrtc.ICEServer) bool {
	for _, server := range servers {
		for _, raw := range server.URLs {
			if _, ok := discoveryURL(raw); ok {
				return true
			}
		}
	}
	return false
}

// DirectOnly keeps STUN discovery for a background upgrade from a live WS
// relay. A TURN path cannot be promoted, so avoid allocating it or starting
// a duplicate media stream over it. Never mutate cached URLs or credentials.
func DirectOnly(servers []webrtc.ICEServer) []webrtc.ICEServer {
	var direct []webrtc.ICEServer
	for _, server := range servers {
		var urls []string
		for _, raw := range server.URLs {
			if address, ok := discoveryURL(raw); ok {
				urls = append(urls, address)
			}
		}
		if len(urls) > 0 {
			direct = append(direct, webrtc.ICEServer{URLs: urls})
		}
	}
	return direct
}

// AllowCandidate also covers addresses supplied by STUN or TURN after Pion
// has applied its local interface filter. Leave mDNS host names to Pion.
func AllowCandidate(c *webrtc.ICECandidate) bool {
	return c != nil && stream.AllowICEIP(net.ParseIP(c.Address))
}
