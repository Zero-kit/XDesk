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

func TestCursorPointUsesDisplayedPixels(t *testing.T) {
	for _, tc := range []struct {
		x, y, w, h   int
		wantX, wantY int
		valid        bool
	}{
		{0, 0, 1920, 1080, 0, 0, true},
		{65535, 65535, 1920, 1080, 1919, 1079, true},
		{32768, 32768, 960, 540, 480, 270, true},
		{65535, 0, 1, 1, 0, 0, true},
		{-1, -1, 1920, 1080, 0, 0, false},
		{0, 65536, 1920, 1080, 0, 0, false},
		{0, 0, 0, 1080, 0, 0, false},
	} {
		x, y, ok := cursorPoint(tc.x, tc.y, tc.w, tc.h)
		if ok != tc.valid || x != tc.wantX || y != tc.wantY {
			t.Fatalf("%+v produced (%d,%d) ok=%t", tc, x, y, ok)
		}
	}
	// Portrait stream on a landscape monitor to the left of the primary,
	// below a local toolbar. Rightmost pixel must stay inside the video.
	vx, vy, w, h, _ := fitVideoViewport(1920, 1080, 1080, 1920)
	dx, dy, ok := cursorPoint(65535, 0, w, h)
	if !ok || -1920+vx+dx != -657 || 40+vy+dy != 40 {
		t.Fatalf("wrong local cursor position: %d,%d", vx+dx, vy+dy)
	}
}

func TestMouseMotionMicrobatch(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	now := time.Now()
	s.SendMouseRel(3, -5)
	if p, delay := s.mouse.take(now); len(p) != 5 || [5]byte(p) != stream.EncodeMouseRel(3, -5) || delay != 0 {
		t.Fatalf("first delta delayed: %x, %s", p, delay)
	}
	for i := 0; i < 16; i++ {
		s.SendMouseRel(-2, 1)
	}
	if p, delay := s.mouse.take(now.Add(125 * time.Microsecond)); len(p) != 0 || delay != 1875*time.Microsecond {
		t.Fatalf("burst split before 2 ms: %x, %s", p, delay)
	}
	if p, delay := s.mouse.take(now.Add(2 * time.Millisecond)); len(p) != 5 || [5]byte(p) != stream.EncodeMouseRel(-32, 16) || delay != 0 {
		t.Fatalf("8 kHz deltas lost: %x, %s", p, delay)
	}
	s.SendMouseRel(2, -2)
	s.SendMouseRel(-2, 2)
	if p, _ := s.mouse.take(now.Add(4 * time.Millisecond)); len(p) != 0 {
		t.Fatalf("empty motion sent: %x", p)
	}
}

func TestPointerBudgetTracksDirectRefreshRate(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	for _, tc := range []struct {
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
		s.mouse.reset()
		now := time.Now()
		s.SendMouseAbs(.2, .4)
		if p, _ := s.mouse.take(now); len(p) == 0 {
			t.Fatal("first movement was delayed")
		}
		s.SendMouseAbs(.3, .7)
		if p, delay := s.mouse.take(now); len(p) != 0 || delay != tc.want {
			t.Fatalf("%s %d Hz: unexpected delay %v", tc.mode, tc.fps, delay)
		}
		s.SendMouseAbs(.7, .8)
		if p, _ := s.mouse.take(now.Add(tc.want)); len(p) != 9 || [9]byte(p) != stream.EncodeMouseAbs(.7, .8, s.mouse.pointerSeq) {
			t.Fatal("batch did not carry the latest position")
		}
	}
}

func TestMouseMotionDiscardsStaleBatches(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	now := time.Now()
	s.SendMouseAbs(.1, .2)
	s.SendMouseAbs(.4, .5)
	if p, _ := s.mouse.take(now); len(p) != 9 || [9]byte(p) != stream.EncodeMouseAbs(.4, .5, 2) {
		t.Fatalf("not the latest position: %x", p)
	}
	s.SendMouseAbs(.7, .8)
	s.SendMouseRel(-1, 2)
	if p, _ := s.mouse.take(now); len(p) != 5 || [5]byte(p) != stream.EncodeMouseRel(-1, 2) {
		t.Fatalf("old absolute position survived lock: %x", p)
	}
	s.SendMouseRel(10, 20)
	s.mouse.reset()
	if p, _ := s.mouse.take(now.Add(time.Second)); len(p) != 0 {
		t.Fatalf("queued delta survived unlock: %x", p)
	}
	s.SendMouseAbs(.1, .3)
	s.SetViewOnly(true)
	s.SendMouseRel(5, 5)
	s.SetViewOnly(false)
	if p, _ := s.mouse.take(now.Add(time.Second)); len(p) != 0 {
		t.Fatalf("pending input survived view-only: %x", p)
	}
}

func TestPointerBudgetRespectsAppliedCaptureAndSelectedICE(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.transportMode = "quic"
	s.handleControlText([]byte(`{"type":"stream.state","fps_cap":120}`))
	if !s.mouse.fastAbs {
		t.Fatal("automatic 120 Hz direct stream retained slow batching")
	}
	s.handleControlText([]byte(`{"type":"stream.state","fps_cap":60}`))
	s.applyStreamPrefs("balanced", 120, false)
	if s.mouse.fastAbs {
		t.Fatal("unconfirmed 120 FPS request increased pointer traffic")
	}
	s.transportMode = "p2p"
	s.handleControlText([]byte(`{"type":"stream.state","fps_cap":120}`))
	if s.mouse.fastAbs {
		t.Fatal("unverified ICE route enabled high polling")
	}
	s.directICE = true
	s.configureMouse()
	if !s.mouse.fastAbs {
		t.Fatal("verified direct ICE stream retained slow batching")
	}
	s.SetAV1Display(0, 60)
	if s.mouse.fastAbs {
		t.Fatal("display refresh reduction ignored")
	}
	s.SetAV1Display(0, 120)
	s.resetAttempt()
	if s.mouse.fastAbs || s.directICE || s.hostFPS != 0 {
		t.Fatal("fast polling leaked across reconnect")
	}
}

func TestMouseWheelOrdersPendingPositionAndModifiers(t *testing.T) {
	active := NewSession(Config{}, Callbacks{})
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	root.handover.active.Store(active)
	conn := stallRelay(t, active)
	root.SendMouseAbs(.12, .34)
	root.SendMouseAbs(.56, .78)
	active.mouse.next = time.Now().Add(time.Hour)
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
	if [stream.MouseAbsSize]byte(conn.packets[0][1:]) != stream.EncodeMouseAbs(.56, .78, 2) ||
		[5]byte(conn.packets[1][1:]) != stream.EncodeMouseWheel(20, -60) ||
		[5]byte(conn.packets[3][1:]) != stream.EncodeMouseWheel(0, 120) ||
		[5]byte(conn.packets[5][1:]) != stream.EncodeMouseWheel(0, -120) {
		t.Fatalf("unexpected wheel order: %x", conn.packets)
	}
	if p, _ := active.mouse.take(time.Now()); len(p) != 5 || [5]byte(p) != stream.EncodeMouseRel(12, -4) {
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
		if pkt, wait := s.mouse.take(time.Now()); len(pkt) != 0 || wait != 0 {
			t.Fatalf("stale pointer after button down=%t: %x", down, pkt)
		}
	}
	s.SendMouseRel(12, -3)
	s.SendMouseButtonRel(0, true)
	if pkt, _ := s.mouse.take(time.Now()); len(pkt) != 5 || [5]byte(pkt) != stream.EncodeMouseRel(12, -3) {
		t.Fatal("relative click lost camera motion")
	}
}

func TestMouseRelativeBurstPreservesRemainder(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	for range 64 {
		s.SendMouseRel(1100, -755)
	}
	now := time.Now()
	var x, y int
	for n := 0; n < 4; n++ {
		pkt, wait := s.mouse.take(now)
		m, ok := stream.DecodeBinaryInput(pkt)
		if !ok || m.Kind != stream.InputBinMouseRel {
			t.Fatalf("bad relative packet %x", pkt)
		}
		x += m.DX
		y += m.DY
		if wait == 0 {
			break
		}
		if wait != relativeMouseInterval {
			t.Fatalf("unexpected retry delay %s", wait)
		}
		now = now.Add(wait)
	}
	if x != 64*1100 || y != 64*-755 || s.mouse.pending {
		t.Fatalf("motion truncated to %d,%d", x, y)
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
		parent.SendMouseRel(20000, -21000)
		parent.SendMouseRel(14000, -13000)
		s.mouse.next = time.Now().Add(time.Hour)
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
		if pkt, delay := s.mouse.take(time.Now().Add(2 * time.Hour)); len(pkt) != 0 || delay != 0 {
			t.Fatalf("batch would fire twice: %x, %s", pkt, delay)
		}
	}
}

func TestMousePointerSequenceAtSampleAndButton(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	s.mouse.pointerSeq = ^uint32(0) - 2
	s.SendMouseAbs(.1, .2)
	s.SendMouseAbs(.2, .3)
	now := time.Now()
	raw, _ := s.mouse.take(now)
	if m, ok := stream.DecodeBinaryInput(raw); !ok || m.PointerSeq != ^uint32(0) {
		t.Fatalf("coalesced sample sequence %x", raw)
	}
	button := map[string]any{"type": "mb", "btn": 0, "dn": true, "has_xy": true, "x": .4, "y": .5}
	s.sendControlPacket(button)
	if button["pointer_seq"] != uint32(1) {
		t.Fatalf("not a nonzero wrapped sequence: %v", button)
	}
	s.mouse.reset()
	s.SendMouseAbs(.7, .8)
	raw, _ = s.mouse.take(now)
	if m, ok := stream.DecodeBinaryInput(raw); !ok || m.PointerSeq != 2 {
		t.Fatalf("reset reused a sequence: %x", raw)
	}
	s.SendMouseButtonRel(0, false)
	s.SendMouseRel(2, -1)
	if raw, _ := s.mouse.take(now); len(raw) != 5 || s.mouse.pointerSeq != 2 {
		t.Fatal("relative input changed absolute order")
	}
}

func TestMousePointerSequenceWarmFallback(t *testing.T) {
	parent := NewSession(Config{ParallelDirect: true}, Callbacks{})
	child := NewSession(Config{}, Callbacks{})
	parent.SendMouseAbs(.1, .2)
	parent.handover.active.Store(child)
	parent.SendMouseAbs(.2, .3)
	parent.SendMouseButton(0, true, .3, .4)
	if child.mouse.pointerSeq != 2 || parent.mouse.pointerSeq != 1 {
		t.Fatal("input sequenced on standby route")
	}
	parent.resumeNativeRoute(child, true)
	packet := map[string]any{"type": "mb", "btn": 0, "dn": false, "has_xy": true, "x": .4, "y": .5}
	parent.sendControlPacket(packet)
	if packet["pointer_seq"] != uint32(2) || parent.mouse.pending || child.mouse.pending {
		t.Fatal("stale batch or restarted sequence on fallback")
	}
}
