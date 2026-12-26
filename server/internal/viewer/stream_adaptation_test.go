package viewer

import (
	"testing"
	"time"
)

func TestGamepadRetryReplacesHeldInput(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.connected.Store(true)
	s.SendGamepadState(0, 1, 0, 0, 0, 0, 0, 0)
	r := &s.gamepads[0]
	if r.seq != 1 || r.state.Buttons != 1 || !s.gamepadPending.Load() {
		t.Fatal("first report did not have a sequence or retries")
	}
	select {
	case <-s.gamepadWake:
	default:
		t.Fatal("first report failed to wake dormant retry loop")
	}
	s.gamepadSeq = ^uint32(0)
	s.SendGamepadState(0, 0, 4, 4, 2048, -2048, 0, 0)
	if r.seq != 1 || r.state.Buttons != 0 || s.inputGamepads != 0 {
		t.Fatalf("expected sequenced neutral report, got %v", r)
	}
	s.SendGamepadState(0, 0, 2, 0, 500, -80, 0, 0)
	if s.gamepadSeq != 1 {
		t.Fatal("stick drift restarted retries")
	}
	first := r.next
	if len(s.gamepadWake) > 0 {
		t.Fatal("replacing a pending report woke the retry loop again")
	}
	if wait := s.retryGamepads(first.Add(-1)); wait != time.Nanosecond {
		t.Fatalf("unexpected retry delay %s", wait)
	}
	if r.remaining != 2 {
		t.Fatal("retry ran too early")
	}
	s.retryGamepads(first)
	if r.remaining != 1 || r.next != first.Add(80*time.Millisecond) {
		t.Fatal("unexpected retry interval")
	}
	if wait := s.retryGamepads(r.next); wait != 0 || s.gamepadPending.Load() {
		t.Fatal("retries should end after two attempts")
	}
	s.SendGamepadState(2, 0, 0, 5, 0, 0, 0, 0)
	s.SetViewOnly(true)
	if s.gamepadPending.Load() || s.inputGamepads != 0 {
		t.Fatal("view-only left pending input")
	}
}

func TestWarmRelayReplaysGamepadWithOwnSequence(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	child := NewSession(Config{}, Callbacks{})
	root.transportMode = "ws-relay"
	root.connected.Store(true)
	child.connected.Store(true)
	root.gamepadSeq = 30
	root.handover.active.Store(child)
	root.SendGamepadState(3, 8, 0, 0, 0, 0, 0, 0)
	root.resumeNativeRoute(child, true)
	r := root.gamepads[3]
	if root.routed() != root || root.inputGamepads != 8 || r.state.Buttons != 8 || r.state.Index != 3 || r.seq != 31 || r.remaining != 0 {
		t.Fatalf("held state was not replayed on relay: %+v", r)
	}
}

func TestWarmRelayRetainsHeldControlsUntilRelease(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	root.connected.Store(true)
	root.mainDisplay.Store(true)
	root.gotFirstFrame.Store(true)
	child := NewSession(Config{}, Callbacks{})
	child.heldKeys = keyBindings{0x57: 0x57}
	child.heldButtons = map[int]bool{1: true}
	root.handover.active.Store(child)
	root.resumeNativeRoute(child, true)
	if root.nativeHandoverIdle() || root.heldKeys[0x57] != 0x57 || !root.heldButtons[1] || len(child.heldKeys)+len(child.heldButtons) != 0 {
		t.Fatal("warm fallback lost ownership of held keyboard or mouse controls")
	}
	root.SetViewOnly(true)
	if !root.nativeHandoverIdle() {
		t.Fatal("view-only did not clear controls transferred from the direct transport")
	}
}

func TestStaticRelayExpectsNewFrameAfterStandby(t *testing.T) {
	var w videoWatch
	now := time.Now()
	w.demandOnly = true
	w.show(now)
	now = now.Add(time.Minute)
	if w.next(now) != 0 {
		t.Fatal("static desktop triggered recovery")
	}
	w.expectFrame(now)
	if w.next(now.Add(2999*time.Millisecond)) != 0 || w.next(now.Add(3*time.Second)) != 1 {
		t.Fatal("no keyframe request after standby")
	}
	if !w.show(now.Add(4*time.Second)) || w.freezes != 0 || w.next(now.Add(time.Minute)) != 0 {
		t.Fatal("standby counted as a freeze or continued recovery")
	}
}

func TestVideoRateMetricsSeparateRequestEncoderAndTransport(t *testing.T) {
	s := NewSession(Config{VideoLimitKbps: 5000}, Callbacks{})
	s.handleControlText([]byte(`{"type":"stream.state","fps_cap":60,"target_kbps":2500,"encoder_kbps":4000,"pipeline":"test"}`))
	s.handleControlText([]byte(`{"type":"stream.metrics","video_send_kbps":1820}`))
	s.lastBitrateKbps = 1700
	got := s.MetricsData(0, 0)
	if got.TargetKbps != 2500 || got.EncoderKbps != 4000 || got.VideoSendKbps != 1820 || got.BitrateKbps != 1700 || got.VideoLimitKbps != 5000 {
		t.Fatalf("rate sample: %+v", got)
	}
	s.handleControlText([]byte(`{"type":"stream.metrics","video_send_kbps":0}`))
	if got := s.MetricsData(0, 0); got.VideoSendKbps != 0 {
		t.Fatalf("lost measured zero: %+v", got)
	}
	s.handleControlText([]byte(`{"type":"stream.metrics"}`))
	if got := s.MetricsData(0, 0); got.VideoSendKbps != -1 {
		t.Fatalf("missing measurement should be unknown: %+v", got)
	}
}
