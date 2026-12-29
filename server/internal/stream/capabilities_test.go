package stream

import "testing"

func TestNegotiateCapabilities(t *testing.T) {
	full := StreamCapabilities{
		ProtocolVersion: StreamProtocolVersion,
		PerFrameQUIC:    true,
		IntraRefresh:    true,
		RFI:             true,
		VideoFEC:        true,
		Chroma444Decode: true,
		HDR10Decode:     true,
	}

	for _, version := range []int{0, 1} {
		legacy := full
		legacy.ProtocolVersion = version
		if NegotiateCapabilities(full, legacy) != (StreamCapabilities{}) ||
			NegotiateCapabilities(legacy, full) != (StreamCapabilities{}) {
			t.Fatalf("v%d enabled optional features", version)
		}
	}

	// Partial peer intersects each capability and takes minimum protocol version.
	partial := StreamCapabilities{
		ProtocolVersion: 2,
		IntraRefresh:    true,
		VideoFEC:        true,
		HDR10Decode:     true,
	}
	got := NegotiateCapabilities(full, partial)
	if got.ProtocolVersion != 2 || !got.IntraRefresh || !got.VideoFEC || !got.HDR10Decode ||
		got.PerFrameQUIC || got.RFI || got.Chroma444Decode {
		t.Fatalf("unexpected intersection: %+v", got)
	}
}
