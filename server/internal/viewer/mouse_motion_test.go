package viewer

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"xdesk/server/internal/stream"
)

func TestCursorStateUnlockTarget(t *testing.T) {
	for _, tc := range []struct {
		locked bool
		fields string
		x, y   int
	}{
		{true, `,"x":120,"y":30`, -1, -1},
		{false, `,"x":0,"y":0`, 0, 0},
		{false, `,"x":65535,"y":32768`, 65535, 32768},
		{false, "", -1, -1},
		{false, `,"x":0`, -1, -1},
		{false, `,"x":null,"y":0`, -1, -1},
		{false, `,"x":0,"y":65536`, -1, -1},
		{false, `,"x":-1,"y":100`, -1, -1},
		{false, `,"x":12.5,"y":0`, -1, -1},
		{false, `,"x":true,"y":"20"`, -1, -1},
	} {
		packet := fmt.Sprintf(`{"type":"cursor.state","locked":%t%s}`, tc.locked, tc.fields)
		calls := 0
		s := NewSession(Config{}, Callbacks{OnCursorState: func(locked bool, x, y int) {
			calls++
			if locked != tc.locked || x != tc.x || y != tc.y {
				t.Fatalf("%s produced %t (%d,%d)", packet, locked, x, y)
			}
		}})
		s.handleControlText([]byte(packet))
		if calls != 1 {
			t.Fatalf("%s produced %d callbacks", packet, calls)
		}
	}
}

func TestPointerBudgetTracksDirectRefreshRate(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	for i, tc := range []struct {
		mode string
		fps  int
		want time.Duration
	}{
		{"ws-relay", 120, 8 * time.Millisecond},
		{"quic", 120, 4 * time.Millisecond},
		{"quic", 60, 8 * time.Millisecond},
		{"quic", 90, 4 * time.Millisecond},
		{"ws-relay", 120, 8 * time.Millisecond},
	} {
		s.transportMode = tc.mode
		s.applyStreamPrefs("original", tc.fps, false)
		s.mouse.Reset()
		now := time.Now()
		s.SendMouseAbs(.2, .4)
		if p, _ := s.mouse.Take(now); len(p) == 0 {
			t.Fatal("first movement was delayed")
		}
		s.SendMouseAbs(.3, .7)
		if p, delay := s.mouse.Take(now); len(p) != 0 || delay != tc.want {
			t.Fatalf("%s %d Hz: unexpected delay %v", tc.mode, tc.fps, delay)
		}
		s.SendMouseAbs(.7, .8)
		if p, _ := s.mouse.Take(now.Add(tc.want)); len(p) != 9 || [9]byte(p) != stream.EncodeMouseAbs(.7, .8, uint32((i+1)*3)) {
			t.Fatal("batch did not carry the latest position")
		}
	}
}

func TestMouseMotionDiscardsStaleBatches(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	now := time.Now()
	s.SendMouseAbs(.1, .2)
	s.SendMouseAbs(.4, .5)
	if p, _ := s.mouse.Take(now); len(p) != 9 || [9]byte(p) != stream.EncodeMouseAbs(.4, .5, 2) {
		t.Fatalf("not the latest position: %x", p)
	}
	s.SendMouseAbs(.7, .8)
	s.SendMouseRel(-1, 2)
	if p, _ := s.mouse.Take(now); len(p) != 5 || [5]byte(p) != stream.EncodeMouseRel(-1, 2) {
		t.Fatalf("old absolute position survived lock: %x", p)
	}
	s.SendMouseRel(10, 20)
	s.mouse.Reset()
	if p, _ := s.mouse.Take(now.Add(time.Second)); len(p) != 0 {
		t.Fatalf("queued delta survived unlock: %x", p)
	}
	s.SendMouseAbs(.1, .3)
	s.SetViewOnly(true)
	s.SendMouseRel(5, 5)
	s.SetViewOnly(false)
	if p, _ := s.mouse.Take(now.Add(time.Second)); len(p) != 0 {
		t.Fatalf("pending input survived view-only: %x", p)
	}
}

func TestPointerBudgetRespectsAppliedCaptureAndSelectedICE(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	fast := func() bool {
		s.mouse.Reset()
		now := time.Now()
		s.SendMouseAbs(.1, .3)
		s.mouse.Take(now)
		s.SendMouseAbs(.2, .5)
		_, delay := s.mouse.Take(now)
		s.mouse.Reset()
		return delay == 4*time.Millisecond
	}
	s.transportMode = "quic"
	s.handleControlText([]byte(`{"type":"stream.state","fps_cap":120}`))
	if !fast() {
		t.Fatal("automatic 120 Hz direct stream retained slow batching")
	}
	s.handleControlText([]byte(`{"type":"stream.state","fps_cap":60}`))
	s.applyStreamPrefs("balanced", 120, false)
	if fast() {
		t.Fatal("unconfirmed 120 FPS request increased pointer traffic")
	}
	s.transportMode = "p2p"
	s.handleControlText([]byte(`{"type":"stream.state","fps_cap":120}`))
	if fast() {
		t.Fatal("unverified ICE route enabled high polling")
	}
	s.directICE = true
	s.configureMouse()
	if !fast() {
		t.Fatal("verified direct ICE stream retained slow batching")
	}
	s.SetAV1Display(0, 60)
	if fast() {
		t.Fatal("display refresh reduction ignored")
	}
	s.SetAV1Display(0, 120)
	s.resetAttempt()
	if fast() || s.directICE || s.hostFPS != 0 {
		t.Fatal("fast polling leaked across reconnect")
	}
}

func TestMouseWheelOrdersPendingPositionAndModifiers(t *testing.T) {
	active := NewSession(Config{}, Callbacks{})
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	root.handover.active.Store(active)
	conn := stallRelay(t, active)
	root.SendMouseAbs(0, 0)
	active.mouse.Take(time.Now().Add(time.Hour))
	root.SendMouseAbs(.12, .34)
	root.SendMouseAbs(.56, .78)
	root.SendMouseWheelXY(20, -60)
	root.SendKey(0x11, true)
	root.SendMouseWheel(120)
	root.SendKey(0x11, false)
	root.SendMouseRel(12, -4)
	root.SendMouseWheel(-120)
	close(conn.resume)
	active.relayWS.Stop()
	awaitRelaySignal(t, active.relayWS.Done())
	if len(conn.packets) != 6 {
		t.Fatalf("unexpected packet count: %d", len(conn.packets))
	}
	for i, p := range conn.packets {
		if (p[0] == 3) != (i < 5) {
			t.Fatalf("wrong control channel for packet %d: %x", i, p)
		}
	}
	if [stream.MouseAbsSize]byte(conn.packets[0][1:]) != stream.EncodeMouseAbs(.56, .78, 3) ||
		[5]byte(conn.packets[1][1:]) != stream.EncodeMouseWheel(20, -60) ||
		[5]byte(conn.packets[3][1:]) != stream.EncodeMouseWheel(0, 120) ||
		[5]byte(conn.packets[5][1:]) != stream.EncodeMouseWheel(0, -120) {
		t.Fatalf("unexpected wheel order: %x", conn.packets)
	}
	if p, _ := active.mouse.Take(time.Now()); len(p) != 5 || [5]byte(p) != stream.EncodeMouseRel(12, -4) {
		t.Fatal("scroll consumed pending relative aim")
	}
}

func TestMouseMotionFlushesPendingInputReset(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	conn := stallRelay(t, s)
	s.markInputRelease(releaseFocus)
	s.SendMouseRel(20, 40)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	s.flushMouseMotion(timer)
	close(conn.resume)
	s.relayWS.Stop()
	awaitRelaySignal(t, s.relayWS.Done())
	if len(conn.packets) != 2 || conn.packets[0][0] != stream.RelayControl ||
		string(conn.packets[0][1:]) != `{"type":"input.reset"}` ||
		conn.packets[1][0] != stream.RelayInput ||
		[5]byte(conn.packets[1][1:]) != stream.EncodeMouseRel(20, 40) {
		t.Fatalf("expected reset followed by mouse motion, got %x", conn.packets)
	}
}

func TestMouseAbsoluteButtonSupersedesPendingMotion(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	for _, down := range []bool{true, false} {
		s.SendMouseAbs(.1, .2)
		s.SendMouseButton(0, down, .8, .9)
		if pkt, wait := s.mouse.Take(time.Now()); len(pkt) != 0 || wait != 0 {
			t.Fatalf("stale pointer after button down=%t: %x", down, pkt)
		}
	}
	s.SendMouseRel(12, -3)
	s.SendMouseButtonRel(0, true)
	if pkt, _ := s.mouse.Take(time.Now()); len(pkt) != 5 || [5]byte(pkt) != stream.EncodeMouseRel(12, -3) {
		t.Fatal("relative click lost camera motion")
	}
}

func TestRelativeButtonOrdersPendingAimOnActiveControlChannel(t *testing.T) {
	s, host := uploadRelay(t)
	parent := NewSession(Config{ParallelDirect: true}, Callbacks{})
	parent.handover.active.Store(s)
	read := func() []byte {
		t.Helper()
		_, pkt, err := host.ReadMessage()
		if err != nil || len(pkt) < 2 || pkt[0] != 3 {
			t.Fatalf("expected reliable control frame, got %x: %v", pkt, err)
		}
		return pkt[1:]
	}
	for _, down := range []bool{true, false} {
		// Hold the timer window open without sleeping or racing a worker.
		parent.SendMouseRel(1, 1)
		s.mouse.Take(time.Now().Add(time.Hour))
		parent.SendMouseRel(20000, -21000)
		parent.SendMouseRel(14000, -13000)
		parent.SendMouseButtonRel(0, down)
		for _, want := range [][2]int{{32767, -32768}, {1233, -1232}} {
			m, ok := stream.DecodeBinaryInput(read())
			if !ok || m.Kind != stream.InputBinMouseRel || [2]int{m.DX, m.DY} != want {
				t.Fatalf("wrong motion before down=%t: %+v, want %v", down, m, want)
			}
		}
		var button struct {
			Type string
			Dn   *bool
		}
		if err := json.Unmarshal(read(), &button); err != nil || button.Type != "mb" || button.Dn == nil || *button.Dn != down {
			t.Fatalf("missing button edge down=%t: %+v (%v)", down, button, err)
		}
		if pkt, delay := s.mouse.Take(time.Now().Add(2 * time.Hour)); len(pkt) != 0 || delay != 0 {
			t.Fatalf("batch would fire twice: %x, %s", pkt, delay)
		}
	}
}

func TestMousePointerSequenceWarmFallback(t *testing.T) {
	parent := NewSession(Config{ParallelDirect: true}, Callbacks{})
	child := NewSession(Config{}, Callbacks{})
	parent.SendMouseAbs(.1, .2)
	parent.handover.active.Store(child)
	parent.SendMouseAbs(.2, .3)
	parent.SendMouseButton(0, true, .3, .4)
	checkChild := map[string]any{"type": "mb", "btn": 0, "dn": false, "has_xy": true, "x": .3, "y": .4}
	child.sendControlPacket(checkChild)
	if checkChild["pointer_seq"] != uint32(3) {
		t.Fatal("input sequenced on standby route")
	}
	parent.resumeNativeRoute(child, true)
	packet := map[string]any{"type": "mb", "btn": 0, "dn": false, "has_xy": true, "x": .4, "y": .5}
	parent.sendControlPacket(packet)
	if packet["pointer_seq"] != uint32(2) || pendingMotion(parent) || pendingMotion(child) {
		t.Fatal("stale batch or restarted sequence on fallback")
	}
}

func pendingMotion(s *Session) bool {
	pkt, _ := s.mouse.Take(time.Now().Add(time.Hour))
	return len(pkt) > 0
}
