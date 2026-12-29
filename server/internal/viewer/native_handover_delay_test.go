package viewer

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestWarmDirectRTTRequiresSustainedRegressionAndLiveRelay(t *testing.T) {
	for _, tc := range []struct {
		name    string
		relay   int64
		standby int64
		samples []int64
		block   func(*Session, *Session)
		revert  bool
	}{
		{"slower direct", 18, 12, []int64{67, 65, 69}, nil, true},
		{"real zero baseline", 0, 0, []int64{45, 51, 40}, nil, true},
		{"unknown baseline", -1, 1, []int64{89, 95, 80}, nil, false},
		{"live relay was slow", 70, 1, []int64{54, 53, 65}, nil, false},
		{"standby now slow", 15, 70, []int64{90, 76, 79}, nil, false},
		{"standby gone", 15, -1, []int64{90, 76, 79}, nil, false},
		{"fast LAN", 1, 0, []int64{3, 2, 5}, nil, false},
		{"similar WAN", 120, 10, []int64{153, 158, 160}, nil, false},
		{"transient spike", 18, 8, []int64{85, 86, 19, 93, 88}, nil, false},
		{"no new pong", 18, 1, []int64{90, -1, -1}, nil, false},
		{"held input", 18, 8, []int64{66, 69, 70}, func(_, c *Session) { c.heldKeys = keyBindings{1: 1} }, false},
		{"file transfer", 18, 8, []int64{66, 69, 70}, func(_, c *Session) { c.upload.Store(&fileUpload{}) }, false},
		{"manual route", 18, 8, []int64{66, 69, 70}, func(s, _ *Session) { s.cfg.TransportMode = "turn" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSession(Config{ParallelDirect: true}, Callbacks{})
			s.ctx, s.cancel = context.WithCancel(context.Background())
			defer s.cancel()
			conn := stallRelay(t, s)
			// Keep the relay writer deliberately blocked. Network feedback
			// below uses synthetic arrival times on the controller clock.
			child := NewSession(Config{}, Callbacks{})
			child.ctx, child.cancel = context.WithCancel(s.ctx)
			defer child.cancel()
			child.transportMode = "quic"
			for _, route := range []*Session{s, child} {
				route.connected.Store(true)
				route.gotFirstFrame.Store(true)
				route.mainDisplay.Store(true)
			}
			now := time.Now()
			m := s.handover
			m.active.Store(child)
			m.trial, m.done = child, make(chan struct{})
			m.warm = time.NewTimer(time.Hour)
			defer m.warm.Stop()
			m.delay = handoverDelay{relayMS: tc.relay, last: now}
			if tc.block != nil {
				tc.block(s, child)
			}
			for i, sample := range tc.samples {
				now = now.Add(time.Second)
				if sample >= 0 {
					child.lastPongAt, child.lastRTTMs = now, sample
				}
				s.watchVideo(now)
				// Two observations of one pong must never be two votes.
				s.watchVideo(now.Add(time.Millisecond))
				if i == 1 && tc.standby >= 0 && !m.delay.recheck.IsZero() {
					s.lastPongAt, s.lastRTTMs = now.Add(time.Duration(tc.standby)*time.Millisecond), tc.standby
				}
				if i < 2 && child.ctx.Err() != nil {
					t.Fatal("fell back on fewer than three independent RTT samples")
				}
			}
			if (child.ctx.Err() != nil) != tc.revert {
				t.Fatalf("unexpected handover result, delay=%+v", m.delay)
			}
			if tc.revert {
				close(conn.resume)
				s.completeNativeDirect(child, nil)
				if s.routed() != s || s.retryViaRelay.Load() || m.retryAfter() < time.Minute {
					t.Fatal("slow route did not resume standby with a long probe cooldown")
				}
			}
		})
	}
}

func TestFeedbackConsumesEachPongOnlyOnce(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.pingAt = time.Now().Add(-50 * time.Millisecond)
	s.pingSequence = 42
	s.handleControlText([]byte(`{"type":"relay.pong","ts":41}`))
	if !s.lastPongAt.IsZero() {
		t.Fatal("accepted a stale pong")
	}
	reply := []byte(fmt.Sprintf(`{"type":"relay.pong","ts":%d}`, s.pingSequence))
	s.handleControlText(reply)
	var last time.Time
	if rtt := s.nextRTT(time.Now(), &last); rtt < 50 {
		t.Fatalf("missing network sample: %d", rtt)
	}
	s.handleControlText(reply)
	if got := s.nextRTT(time.Now(), &last); got != -1 || s.recentRTT(time.Now()) < 50 {
		t.Fatal("one reply must remain visible in the HUD without advancing ABR twice")
	}
}
