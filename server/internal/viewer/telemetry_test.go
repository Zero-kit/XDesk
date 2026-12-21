package viewer

import (
	"testing"
	"time"
)

func TestTelemetryStartsUnknownAndPongsExpire(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	if m := s.MetricsData(0, 0); m.RTTMs != -1 || m.FPS != -1 || m.BitrateKbps != -1 {
		t.Fatalf("unexpected initial readings: %+v", m)
	}
	now := time.Now()
	s.lastPongAt = now.Add(-4 * time.Second)
	s.pingAt = now
	s.lastRTTMs = 12
	if s.MetricsData(0, 0).RTTMs != -1 {
		t.Fatal("outgoing ping refreshed stale reading")
	}
	s.lastPongAt = now
	s.lastRTTMs = 0
	if s.MetricsData(0, 0).RTTMs != 0 {
		t.Fatal("lost real zero")
	}
}
