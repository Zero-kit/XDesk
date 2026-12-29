package iceconfig

import (
	"slices"
	"strings"
	"testing"

	"github.com/pion/webrtc/v4"
)

func TestSTUNAddresses(t *testing.T) {
	servers := []webrtc.ICEServer{
		{URLs: []string{"turn:relay:3478", " STuN:host:3478?transport=udp ", "stun:"}},
		{URLs: []string{"stun://[::1]:9000", "stuns:host:5349"}},
	}
	if got := STUNAddresses(servers); !slices.Equal(got, []string{"host:3478", "[::1]:9000"}) {
		t.Fatal(got)
	}
}

func TestICEResponseSizeLimit(t *testing.T) {
	const response = `{"ice_servers":[{"urls":"stun:host:3478"}]}`
	if servers, err := decode(strings.NewReader(response)); err != nil || len(servers) != 1 {
		t.Fatalf("valid response rejected: %v", err)
	}
	if _, err := decode(strings.NewReader(response + strings.Repeat(" ", 256<<10))); err == nil {
		t.Fatal("accepted an oversized ICE response")
	}
}
