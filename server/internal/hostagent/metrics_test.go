package hostagent

import "testing"

func TestVideoSendRates(t *testing.T) {
	prev := videoTotals{frames: 10, payloadBytes: 1000}
	next := videoTotals{frames: 85, payloadBytes: 157250}
	// A late tick should still report decimal kbps over the elapsed interval.
	if got := next.rates(prev, 1.25); got["type"] != "stream.metrics" || got["send_fps"] != 60.0 || got["video_send_kbps"] != 1000.0 {
		t.Fatalf("busy sample: %v", got)
	}
	if got := next.rates(next, 1); got["send_fps"] != 0.0 || got["video_send_kbps"] != 0.0 {
		t.Fatalf("idle sample: %v", got)
	}
}
