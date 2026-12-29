package inputqueue

import (
	"testing"
	"time"

	"xdesk/server/internal/stream"
)

func allowMotion() bool { return true }

func TestMouseMotionMicrobatch(t *testing.T) {
	var m Motion
	now := time.Now()
	m.Relative(3, -5, allowMotion)
	if p, delay := m.Take(now); len(p) != 5 || [5]byte(p) != stream.EncodeMouseRel(3, -5) || delay != 0 {
		t.Fatalf("first delta delayed: %x, %s", p, delay)
	}
	for i := 0; i < 16; i++ {
		m.Relative(-2, 1, allowMotion)
	}
	if p, delay := m.Take(now.Add(125 * time.Microsecond)); len(p) != 0 || delay != 1875*time.Microsecond {
		t.Fatalf("burst split before 2 ms: %x, %s", p, delay)
	}
	if p, delay := m.Take(now.Add(2 * time.Millisecond)); len(p) != 5 || [5]byte(p) != stream.EncodeMouseRel(-32, 16) || delay != 0 {
		t.Fatalf("8 kHz deltas lost: %x, %s", p, delay)
	}
	m.Relative(2, -2, allowMotion)
	m.Relative(-2, 2, allowMotion)
	if p, _ := m.Take(now.Add(4 * time.Millisecond)); len(p) != 0 {
		t.Fatalf("empty motion sent: %x", p)
	}
}

func TestMouseRelativeBurstPreservesRemainder(t *testing.T) {
	var m Motion
	for range 64 {
		m.Relative(1100, -755, allowMotion)
	}
	now := time.Now()
	var x, y int
	for n := 0; n < 4; n++ {
		pkt, wait := m.Take(now)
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
	if x != 64*1100 || y != 64*-755 || m.pending {
		t.Fatalf("motion truncated to %d,%d", x, y)
	}
}

func TestMousePointerSequenceAtSampleAndButton(t *testing.T) {
	var m Motion
	m.pointerSeq = ^uint32(0) - 2
	m.Absolute(.1, .2, allowMotion)
	m.Absolute(.2, .3, allowMotion)
	now := time.Now()
	raw, _ := m.Take(now)
	if m, ok := stream.DecodeBinaryInput(raw); !ok || m.PointerSeq != ^uint32(0) {
		t.Fatalf("coalesced sample sequence %x", raw)
	}
	if button := m.PositionedButton(); button != uint32(1) {
		t.Fatalf("not a nonzero wrapped sequence: %v", button)
	}
	m.Reset()
	m.Absolute(.7, .8, allowMotion)
	raw, _ = m.Take(now)
	if m, ok := stream.DecodeBinaryInput(raw); !ok || m.PointerSeq != 2 {
		t.Fatalf("reset reused a sequence: %x", raw)
	}
	m.Relative(2, -1, allowMotion)
	if raw, _ := m.Take(now); len(raw) != 5 || m.pointerSeq != 2 {
		t.Fatal("relative input changed absolute order")
	}
}

func TestMotionPolicyAndWake(t *testing.T) {
	var m Motion
	deny := func() bool { return false }
	if m.Relative(1, 2, deny) || m.Absolute(.1, .2, deny) || m.pending || m.pointerSeq != 0 {
		t.Fatal("blocked reports changed the batch")
	}
	if !m.Relative(1, 2, allowMotion) || m.Relative(3, 4, allowMotion) || !m.Absolute(.6, .7, allowMotion) {
		t.Fatal("wake only on first sample and mode changes")
	}
	m.Reset()
	if !m.Absolute(.6, .7, allowMotion) {
		t.Fatal("missing wake after reset")
	}
}
