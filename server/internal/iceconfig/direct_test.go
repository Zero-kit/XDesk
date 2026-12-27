package iceconfig

import (
	"slices"
	"testing"

	"github.com/pion/webrtc/v4"
)

func TestDirectOnlyKeepsDiscoveryWithoutMutatingCache(t *testing.T) {
	urls := []string{
		"turn:relay.example:3478", " STuN:server.example:3478?transport=udp ",
		"turns:relay.example", "stuns:[::1]:5349", "stun:", "stun:invalid:99999",
	}
	servers := []webrtc.ICEServer{
		{URLs: slices.Clone(urls), Username: "name", Credential: "secret"},
		{URLs: []string{"turn:other.example"}},
	}
	got := DirectOnly(servers)
	if len(got) != 1 || !slices.Equal(got[0].URLs, []string{"STuN:server.example:3478", "stuns:[::1]:5349"}) ||
		got[0].Username != "" || got[0].Credential != nil {
		t.Fatalf("unexpected direct discovery servers: %+v", got)
	}
	got[0].URLs[0] = ""
	if !slices.Equal(servers[0].URLs, urls) || servers[0].Username != "name" || servers[0].Credential != "secret" {
		t.Fatal("probe modified the cached foreground server list")
	}
	if len(DirectOnly(servers[1:])) != 0 {
		t.Fatal("TURN-only deployment should still allow LAN host candidates")
	}
}

func TestAllowCandidateFiltersProxyAddressesAfterGathering(t *testing.T) {
	if AllowCandidate(nil) {
		t.Fatal("nil marks the end of gathering")
	}
	for _, typ := range []webrtc.ICECandidateType{
		webrtc.ICECandidateTypeHost, webrtc.ICECandidateTypeSrflx, webrtc.ICECandidateTypeRelay,
	} {
		for _, addr := range []string{"198.18.7.1", "198.19.255.1", "::ffff:198.18.1.2"} {
			if AllowCandidate(&webrtc.ICECandidate{Typ: typ, Address: addr}) {
				t.Errorf("%s advertised proxy address %s", typ, addr)
			}
		}
		for _, addr := range []string{"192.168.2.3", "100.64.1.1", "2001:db8::1234", "device.local"} {
			if !AllowCandidate(&webrtc.ICECandidate{Typ: typ, Address: addr}) {
				t.Errorf("%s filtered usable address %s", typ, addr)
			}
		}
	}
}
