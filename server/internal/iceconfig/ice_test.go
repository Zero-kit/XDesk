package iceconfig

import (
	"slices"
	"testing"

	"github.com/pion/webrtc/v4"
)

func TestSTUNAddresses(t *testing.T) {
	servers := []webrtc.ICEServer{
		{URLs: []string{"turn:relay:3478", " STuN:host:3478?transport=udp ", "stun:"}},
		{URLs: []string{"stun:[::1]:9000", "stuns:host:5349"}},
	}
	if got := STUNAddresses(servers); !slices.Equal(got, []string{"host:3478", "[::1]:9000"}) {
		t.Fatal(got)
	}
}
