package viewer

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/relayqueue"
)

// Stall the writer before it can inspect its first payload. Test progress
// depends on explicit signals, never on kernel socket buffer sizes.
type stalledRelay struct {
	started, resume, closed chan struct{}
	first, closeOnce        sync.Once
	packets                 [][]byte
}

func (c *stalledRelay) SetWriteDeadline(time.Time) error { return nil }
func (c *stalledRelay) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return nil
}
func (c *stalledRelay) WriteMessage(_ int, data []byte) error {
	c.first.Do(func() { close(c.started) })
	select {
	case <-c.closed:
		return errors.New("closed")
	case <-c.resume:
		c.packets = append(c.packets, data)
		return nil
	}
}

func stallRelay(t *testing.T, s *Session) *stalledRelay {
	t.Helper()
	conn := &stalledRelay{started: make(chan struct{}), resume: make(chan struct{}), closed: make(chan struct{})}
	s.transportMode = "ws-relay"
	s.connected.Store(true)
	s.relayWS = relayqueue.New(conn, &s.inputSent)
	t.Cleanup(s.closeRelay)
	return conn
}

func awaitRelaySignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(time.Second):
		t.Fatal("relay stalled")
	}
}

func TestRelayStalledWritePreservesInputAndReleaseOrder(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	conn := stallRelay(t, s)
	returned := make(chan struct{})
	go func() {
		raw := stream.EncodeMouseWheel(-120, 0)
		s.sendInputBinary(raw[:])
		clear(raw[:]) // the enqueue must own its snapshot
		s.SendKey(0x41, true)
		s.SendMouseRel(8, -9)
		s.SendMouseButtonRel(0, true)
		s.SetViewOnly(true)
		close(returned)
	}()
	awaitRelaySignal(t, conn.started)
	awaitRelaySignal(t, returned)
	close(conn.resume)
	s.relayWS.Stop()
	awaitRelaySignal(t, s.relayWS.Done())
	if len(conn.packets) != 8 || s.inputSent.Load() != 8 || s.relayWS.PendingBytes() != 0 {
		t.Fatalf("expected 8 writes, got %d", len(conn.packets))
	}
	if packet := conn.packets[0]; packet[0] != 4 || [5]byte(packet[1:]) != stream.EncodeMouseWheel(-120, 0) {
		t.Fatalf("wheel buffer changed after enqueue: %x", packet)
	}
	if packet := conn.packets[2]; packet[0] != 3 || [5]byte(packet[1:]) != stream.EncodeMouseRel(8, -9) {
		t.Fatalf("pending aim not sent before click: %x", packet)
	}
	for i, want := range map[int]string{1: "key", 3: "mb", 4: "key", 5: "mb", 6: "stream.prefs", 7: "clipboard.prefs"} {
		packet := conn.packets[i]
		var fields map[string]any
		if packet[0] != 3 || json.Unmarshal(packet[1:], &fields) != nil || fields["type"] != want ||
			(want == "key" && fields["down"] != (i == 1)) || (want == "mb" && fields["dn"] != (i == 3)) {
			t.Fatalf("unexpected frame %d: %q", i, packet)
		}
	}
}

func TestRelaySaturationRetiresOnlyTheBlockedRoute(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	conn := stallRelay(t, s)
	w := s.relayWS
	s.SendKey(0x11, true)
	awaitRelaySignal(t, conn.started)
	for range relayqueue.MaxFrames {
		s.SendMouseWheel(120)
	}
	s.SendKey(0x11, false)
	awaitRelaySignal(t, conn.closed)
	awaitRelaySignal(t, w.Done())
	if w.Send(3, []byte("late")) {
		t.Fatal("retired route accepted a stale control")
	}
	replacement := stallRelay(t, s)
	close(replacement.resume)
	s.SendKey(0x41, true)
	s.drainRelay()
	awaitRelaySignal(t, s.relayWS.Done())
	if len(replacement.packets) != 1 {
		t.Fatalf("queued input crossed reconnect: %d packets", len(replacement.packets))
	}
}

func TestRelayBlockedHoverOnlySupersedesConsecutivePositions(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	conn := stallRelay(t, s)
	send := func(seq uint32) {
		raw := stream.EncodeMouseAbs(.4, .7, seq)
		s.sendInputBinary(raw[:])
		clear(raw[:])
	}
	send(1)
	awaitRelaySignal(t, conn.started)
	for seq := uint32(2); seq <= 1000; seq++ {
		send(seq)
	}
	s.SendMouseWheel(120)
	send(1001)
	send(1002)
	s.SendKey(0x41, true)
	send(1003)
	s.SendKey(0x41, false)
	close(conn.resume)
	s.relayWS.Stop()
	awaitRelaySignal(t, s.relayWS.Done())
	if len(conn.packets) != 7 || s.inputSent.Load() != 7 || s.relayWS.PendingBytes() != 0 {
		t.Fatalf("stale hover queue or dropped input: got %d writes", len(conn.packets))
	}
	for i, seq := range map[int]uint32{0: 1, 1: 1000, 3: 1002, 5: 1003} {
		packet := conn.packets[i]
		if packet[0] != 4 || [stream.MouseAbsSize]byte(packet[1:]) != stream.EncodeMouseAbs(.4, .7, seq) {
			t.Fatalf("position crossed control barrier or mutated during write: %x", packet)
		}
	}
	if packet := conn.packets[2]; packet[0] != 4 || [5]byte(packet[1:]) != stream.EncodeMouseWheel(0, 120) {
		t.Fatalf("wheel lost: %x", packet)
	}
	for _, i := range []int{4, 6} {
		var key keyboardPacket
		if json.Unmarshal(conn.packets[i][1:], &key) != nil || key.VK != 0x41 || key.Down != (i == 4) {
			t.Fatalf("lost key edge: %s", conn.packets[i])
		}
	}
}

func TestCloseReleasesHeldInputOnActiveRoute(t *testing.T) {
	for _, route := range []string{"original", "promoted"} {
		t.Run(route, func(t *testing.T) {
			active := NewSession(Config{CmdCtrlSwap: true}, Callbacks{})
			conn := stallRelay(t, active)
			close(conn.resume)
			writer := active.relayWS
			root := active
			if route == "promoted" {
				root = NewSession(Config{ParallelDirect: true}, Callbacks{})
				root.handover.active.Store(active)
			}

			root.SendKey(0x5b, true)
			root.SendMouseButtonRel(1, true)
			root.SendGamepadState(0, 1, 0, 0, 0, 0, 0, 0)
			root.SendMouseRel(3, 4)
			root.Close()
			root.SendMouseRel(1, 2)
			root.SendGamepadState(0, 1, 0, 0, 0, 0, 0, 0)
			if active != root {
				// A promoted session owns its own transport until its worker exits.
				active.drainRelay()
			}
			awaitRelaySignal(t, writer.Done())
			if len(conn.packets) != 6 {
				t.Fatalf("expected three presses and three releases, got %d packets", len(conn.packets))
			}
			for i, want := range []string{"key", "mb", "gamepad.reset"} {
				packet := conn.packets[3+i]
				var fields map[string]any
				if packet[0] != 3 || json.Unmarshal(packet[1:], &fields) != nil || fields["type"] != want ||
					(want == "key" && (fields["vk"] != float64(0x11) || fields["down"] != false)) ||
					(want == "mb" && (fields["btn"] != float64(1) || fields["dn"] != false)) ||
					(want == "gamepad.reset" && fields["gamepad_seq"] != float64(2)) {
					t.Fatalf("unexpected %s release: %q", want, packet)
				}
			}
			if len(active.heldKeys) != 0 || len(active.heldButtons) != 0 || active.inputGamepads != 0 || pendingMotion(active) {
				t.Fatal("pending input survived close")
			}
		})
	}
}

func TestCloseBoundsWaitForBlockedInput(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	conn := stallRelay(t, s)
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	go s.Close()
	awaitRelaySignal(t, conn.closed)
}

func TestRelayFileWriterUnblocksOnDisconnect(t *testing.T) {
	s := NewSession(Config{}, Callbacks{})
	conn := stallRelay(t, s)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		if s.sendControlRaw(stream.EncodeFileChunk(stream.FileChunkUpload, "test", 0, []byte("chunk"))) {
			t.Error("file progress advanced before write")
		}
	}()
	awaitRelaySignal(t, conn.started)
	s.closeRelay()
	awaitRelaySignal(t, finished)
}
