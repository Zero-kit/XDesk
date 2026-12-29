package viewer

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"testing"
	"time"

	"github.com/pion/rtp"
	"xdesk/server/internal/viewer/reassembly"
)

func newRTPFrameAssembler(hevc bool, wait time.Duration) *reassembly.Assembler {
	if hevc {
		return reassembly.New("H.265", wait)
	}
	return reassembly.New("H.264", wait)
}

func makeFUA(seq uint16, ts uint32, marker bool, indicator, fuHdr byte, body ...byte) *rtp.Packet {
	payload := append([]byte{indicator, fuHdr}, body...)
	return &rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			SequenceNumber: seq,
			Timestamp:      ts,
			Marker:         marker,
		},
		Payload: payload,
	}
}

func makeSingleNAL(seq uint16, ts uint32, marker bool, nal ...byte) *rtp.Packet {
	return &rtp.Packet{
		Header: rtp.Header{
			Version:        2,
			SequenceNumber: seq,
			Timestamp:      ts,
			Marker:         marker,
		},
		Payload: nal,
	}
}

func TestRTPReorderInOrderMultiPacket(t *testing.T) {
	asm := newRTPFrameAssembler(false, 30*time.Millisecond)
	t0 := time.Unix(1000, 0)

	frames, pli := asm.Push(makeFUA(10, 9000, false, 0x7C, 0x81, 0x11), t0)
	if len(frames) != 0 || pli {
		t.Fatalf("expected buffering on first fragment, got frames=%d pli=%v", len(frames), pli)
	}
	frames, pli = asm.Push(makeFUA(11, 9000, false, 0x7C, 0x01, 0x22), t0)
	if len(frames) != 0 || pli {
		t.Fatalf("expected buffering on middle fragment, got frames=%d pli=%v", len(frames), pli)
	}
	frames, pli = asm.Push(makeFUA(12, 9000, true, 0x7C, 0x41, 0x33), t0)
	if pli || len(frames) != 1 {
		t.Fatalf("expected 1 frame immediately with pli=false, got frames=%d pli=%v", len(frames), pli)
	}
	want := []byte{0x00, 0x00, 0x00, 0x01, 0x61, 0x11, 0x22, 0x33}
	if !bytes.Equal(frames[0], want) {
		t.Fatalf("unexpected frame bytes: got %x want %x", frames[0], want)
	}
	if asm.Dropped() != 0 {
		t.Fatalf("expected 0 dropped frames, got %d", asm.Dropped())
	}
}

func TestRTPReorderOutOfOrderNACKRecovery(t *testing.T) {
	asm := newRTPFrameAssembler(false, 30*time.Millisecond)
	t0 := time.Unix(1000, 0)

	frames, pli := asm.Push(makeFUA(100, 18000, false, 0x7C, 0x81, 0xAA), t0)
	if len(frames) != 0 || pli {
		t.Fatalf("unexpected output on seq 100")
	}
	frames, pli = asm.Push(makeFUA(102, 18000, true, 0x7C, 0x41, 0xCC), t0.Add(2*time.Millisecond))
	if len(frames) != 0 || pli {
		t.Fatalf("expected buffering on gap at seq 101, got frames=%d pli=%v", len(frames), pli)
	}
	frames, pli = asm.Push(makeFUA(101, 18000, false, 0x7C, 0x01, 0xBB), t0.Add(8*time.Millisecond))
	if pli || len(frames) != 1 {
		t.Fatalf("expected reordered frame on seq 101 arrival, got frames=%d pli=%v", len(frames), pli)
	}
	want := []byte{0x00, 0x00, 0x00, 0x01, 0x61, 0xAA, 0xBB, 0xCC}
	if !bytes.Equal(frames[0], want) {
		t.Fatalf("unexpected reordered frame: got %x want %x", frames[0], want)
	}
	if asm.Dropped() != 0 {
		t.Fatalf("expected 0 dropped frames, got %d", asm.Dropped())
	}
}

func TestRTPReorderIgnoresLateDuplicate(t *testing.T) {
	asm := newRTPFrameAssembler(false, 30*time.Millisecond)
	t0 := time.Unix(1000, 0)

	_, _ = asm.Push(makeFUA(100, 1000, false, 0x7C, 0x81, 0x01), t0)
	_, _ = asm.Push(makeFUA(101, 1000, false, 0x7C, 0x01, 0x02), t0)
	frames, _ := asm.Push(makeFUA(102, 1000, true, 0x7C, 0x41, 0x03), t0)
	if len(frames) != 1 {
		t.Fatalf("expected first frame")
	}

	// Late duplicate seq 99 should be ignored without affecting frame 2.
	frames, pli := asm.Push(makeSingleNAL(99, 500, true, 0x61, 0x99), t0.Add(5*time.Millisecond))
	if len(frames) != 0 || pli {
		t.Fatalf("expected late duplicate ignored, got frames=%d pli=%v", len(frames), pli)
	}

	_, _ = asm.Push(makeFUA(103, 4000, false, 0x7C, 0x81, 0x0A), t0.Add(16*time.Millisecond))
	frames, pli = asm.Push(makeFUA(104, 4000, true, 0x7C, 0x41, 0x0B), t0.Add(16*time.Millisecond))
	if pli || len(frames) != 1 {
		t.Fatalf("expected clean next frame, got frames=%d pli=%v", len(frames), pli)
	}
	want := []byte{0x00, 0x00, 0x00, 0x01, 0x61, 0x0A, 0x0B}
	if !bytes.Equal(frames[0], want) {
		t.Fatalf("unexpected frame bytes: got %x want %x", frames[0], want)
	}
}

func TestRTPReorderPermanentLossSkipsAndRequestsPLI(t *testing.T) {
	asm := newRTPFrameAssembler(false, 30*time.Millisecond)
	t0 := time.Unix(1000, 0)

	_, _ = asm.Push(makeFUA(200, 1, false, 0x7C, 0x81, 0x01), t0)
	_, _ = asm.Push(makeFUA(202, 1, true, 0x7C, 0x41, 0x03), t0)

	// After maxWait (35ms), seq 203 for TS=2 arrives: TS=1 should be dropped, PLI requested, TS=2 emitted.
	frames, pli := asm.Push(makeSingleNAL(203, 2, true, 0x65, 0x88), t0.Add(35*time.Millisecond))
	if !pli {
		t.Fatalf("expected needPLI=true after permanent packet loss")
	}
	if len(frames) != 1 {
		t.Fatalf("expected TS=2 frame emitted, got %d frames", len(frames))
	}
	want := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88}
	if !bytes.Equal(frames[0], want) {
		t.Fatalf("unexpected TS=2 frame: got %x want %x", frames[0], want)
	}
	if asm.Dropped() != 1 {
		t.Fatalf("expected 1 dropped frame, got %d", asm.Dropped())
	}
}

func TestRTPReorderWraparound16Bit(t *testing.T) {
	asm := newRTPFrameAssembler(false, 30*time.Millisecond)
	t0 := time.Unix(1000, 0)

	_, _ = asm.Push(makeFUA(65534, 9000, false, 0x7C, 0x81, 0x10), t0)
	_, _ = asm.Push(makeFUA(0, 9000, false, 0x7C, 0x01, 0x30), t0.Add(1*time.Millisecond))
	_, _ = asm.Push(makeFUA(1, 9000, true, 0x7C, 0x41, 0x40), t0.Add(1*time.Millisecond))
	frames, pli := asm.Push(makeFUA(65535, 9000, false, 0x7C, 0x01, 0x20), t0.Add(3*time.Millisecond))
	if pli || len(frames) != 1 {
		t.Fatalf("expected wraparound frame emitted cleanly, got frames=%d pli=%v", len(frames), pli)
	}
	want := []byte{0x00, 0x00, 0x00, 0x01, 0x61, 0x10, 0x20, 0x30, 0x40}
	if !bytes.Equal(frames[0], want) {
		t.Fatalf("unexpected wraparound frame: got %x want %x", frames[0], want)
	}
}

func TestRTPReorderLarge250PacketIDRNoPrematureDrop(t *testing.T) {
	asm := newRTPFrameAssembler(false, 30*time.Millisecond)
	t0 := time.Unix(1000, 0)

	const total = 250
	for i := 0; i < total; i++ {
		if i == 10 {
			continue
		}
		seq := uint16(1000 + i)
		hdr := byte(0x05)
		if i == 0 {
			hdr = 0x85
		} else if i == total-1 {
			hdr = 0x45
		}
		frames, pli := asm.Push(makeFUA(seq, 90000, i == total-1, 0x7C, hdr, byte(i)), t0.Add(time.Duration(i/50)*time.Millisecond))
		if len(frames) != 0 || pli {
			t.Fatalf("expected buffering while waiting for packet 10 (at i=%d), got frames=%d pli=%v", i, len(frames), pli)
		}
	}

	frames, pli := asm.Push(makeFUA(1010, 90000, false, 0x7C, 0x05, 10), t0.Add(8*time.Millisecond))
	if pli || len(frames) != 1 {
		t.Fatalf("expected 250-packet IDR assembled intact on packet 10 arrival, got frames=%d pli=%v", len(frames), pli)
	}
	if asm.Dropped() != 0 {
		t.Fatalf("expected 0 dropped frames, got %d", asm.Dropped())
	}
	if len(frames[0]) != 4+1+total {
		t.Fatalf("unexpected assembled IDR length: got %d want %d", len(frames[0]), 4+1+total)
	}
}

func TestRTPReorderDropsLateTailOfSkippedFrame(t *testing.T) {
	asm := newRTPFrameAssembler(false, 30*time.Millisecond)
	t0 := time.Unix(1000, 0)

	// Baseline TS=0 completes cleanly -> expectedSeq is now 300.
	_, _ = asm.Push(makeSingleNAL(299, 0, true, 0x61, 0x01), t0)

	// Packet 300 (FU-A start) for TS=1 is lost; 301 (middle) arrives at t=0.
	_, _ = asm.Push(makeFUA(301, 1, false, 0x7C, 0x01, 0xAA), t0)

	// After maxWait, non-Marker start of TS=2 arrives at seq 310 -> TS=1 skipped, droppedTS recorded.
	frames, pli := asm.Push(makeFUA(310, 2, false, 0x7C, 0x85, 0x11), t0.Add(35*time.Millisecond))
	if !pli || len(frames) != 0 {
		t.Fatalf("expected pli=true and TS=2 waiting for marker, got frames=%d pli=%v", len(frames), pli)
	}

	// Late tail packet 302 (Marker) for TS=1 arrives -> must be ignored and NOT emitted!
	frames, _ = asm.Push(makeFUA(302, 1, true, 0x7C, 0x41, 0xBB), t0.Add(36*time.Millisecond))
	if len(frames) != 0 {
		t.Fatalf("expected late tail of skipped TS=1 frame suppressed, got %d frames", len(frames))
	}

	// Finish TS=2 -> emits cleanly.
	frames, pli = asm.Push(makeFUA(311, 2, true, 0x7C, 0x45, 0x22), t0.Add(37*time.Millisecond))
	if pli || len(frames) != 1 {
		t.Fatalf("expected clean TS=2 frame, got frames=%d pli=%v", len(frames), pli)
	}
	want := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x11, 0x22}
	if !bytes.Equal(frames[0], want) {
		t.Fatalf("unexpected TS=2 frame bytes: got %x want %x", frames[0], want)
	}
}

func TestLargeRTPKeyframeAcrossSequenceWrap(t *testing.T) {
	a := newRTPFrameAssembler(false, 30*time.Millisecond)
	data := make([]byte, 1100)
	const count = 8000
	now := time.Now()
	for i := 0; i < count; i++ {
		header := byte(5)
		if i == 0 {
			header |= 0x80
		}
		if i == count-1 {
			header |= 0x40
		}
		frames, pli := a.Push(makeFUA(uint16(63000+i), 42, i == count-1, 0x7c, header, data...), now)
		if pli {
			t.Fatalf("spurious PLI at fragment %d", i)
		}
		if i == count-1 && (len(frames) != 1 || len(frames[0]) != count*len(data)+5) {
			t.Fatal("incomplete frame")
		}
	}
}

func TestLargeRTPKeyframeLateRepairWithinBudget(t *testing.T) {
	a := newRTPFrameAssembler(false, 30*time.Millisecond)
	start := time.Unix(1000, 0)
	const count = 1200
	const missing = 5
	payload := make([]byte, 1100)
	for i := 0; i < count; i++ {
		if i == missing {
			continue
		}
		header := byte(5)
		if i == 0 {
			header |= 0x80
		} else if i == count-1 {
			header |= 0x40
		}
		pkt := makeFUA(uint16(65000+i), 42, i == count-1, 0x7c, header, payload...)
		frames, pli := a.Push(pkt, start.Add(time.Duration(i)*10*time.Microsecond))
		if pli || len(frames) != 0 {
			t.Fatalf("abandoned a repairable keyframe at packet %d", i)
		}
	}
	repair := makeFUA(65000+missing, 42, false, 0x7c, 5, payload...)
	frames, pli := a.Push(repair, start.Add(20*time.Millisecond))
	if pli || len(frames) != 1 || len(frames[0]) != 5+len(payload)*count || a.Dropped() != 0 {
		t.Fatalf("frames=%d drops=%d pli=%t", len(frames), a.Dropped(), pli)
	}
}

func TestRTPReorderH265SingleAndFU(t *testing.T) {
	asm := newRTPFrameAssembler(true, 30*time.Millisecond)
	t0 := time.Unix(1000, 0)

	// HEVC FU (type 49 -> hdr0 = 49<<1 = 0x62, hdr1 = 0x01) for IDR type 19 (0x13)
	// Fragment 1: S=1, E=0, FuType=19 -> 0x93
	// Fragment 2: S=0, E=1, FuType=19 -> 0x53
	p1 := &rtp.Packet{
		Header:  rtp.Header{Version: 2, SequenceNumber: 1, Timestamp: 9000, Marker: false},
		Payload: []byte{0x62, 0x01, 0x93, 0xAA, 0xBB},
	}
	p2 := &rtp.Packet{
		Header:  rtp.Header{Version: 2, SequenceNumber: 2, Timestamp: 9000, Marker: true},
		Payload: []byte{0x62, 0x01, 0x53, 0xCC, 0xDD},
	}
	frames, pli := asm.Push(p1, t0)
	if len(frames) != 0 || pli {
		t.Fatalf("expected buffering on first H.265 FU fragment")
	}
	frames, pli = asm.Push(p2, t0)
	if pli || len(frames) != 1 {
		t.Fatalf("expected 1 assembled H.265 frame, got %d pli=%v", len(frames), pli)
	}
	// Reconstructed NAL header: (0x62 & 0x81) | (19<<1) = 0x26, byte1 = 0x01
	want := []byte{0x00, 0x00, 0x00, 0x01, 0x26, 0x01, 0xAA, 0xBB, 0xCC, 0xDD}
	if !bytes.Equal(frames[0], want) {
		t.Fatalf("unexpected H.265 frame: got %x want %x", frames[0], want)
	}
}

func TestRTPAggregationAndFragmentOwnership(t *testing.T) {
	for _, tt := range []struct {
		hevc    bool
		packets [][]byte
		want    []byte
	}{
		{false, [][]byte{{24, 0, 2, 0x67, 1, 0, 2, 0x68, 1}, {0x7c, 0x85, 0xab}, {0x7c, 0x45, 0xcd}}, []byte{0, 0, 0, 1, 0x67, 1, 0, 0, 0, 1, 0x68, 1, 0, 0, 0, 1, 0x65, 0xab, 0xcd}},
		{true, [][]byte{{96, 1, 0, 2, 64, 1, 0, 2, 66, 1}, {98, 1, 0x93, 0xab}, {98, 1, 0x53, 0xcd}}, []byte{0, 0, 0, 1, 64, 1, 0, 0, 0, 1, 66, 1, 0, 0, 0, 1, 38, 1, 0xab, 0xcd}},
	} {
		a := newRTPFrameAssembler(tt.hevc, 0)
		for i, p := range tt.packets {
			end := i == len(tt.packets)-1
			frames, pli := a.Push(makeSingleNAL(uint16(i), 1, end, p...), time.Time{})
			if pli || (len(frames) == 1) != end {
				t.Fatalf("hevc=%t packet=%d pli=%t frames=%d", tt.hevc, i, pli, len(frames))
			}
			if end {
				for _, data := range tt.packets {
					clear(data)
				}
				if !bytes.Equal(frames[0], tt.want) {
					t.Fatalf("hevc=%t got %x, want %x", tt.hevc, frames[0], tt.want)
				}
			}
		}
	}
}

func TestRTPMalformedFrameRecovery(t *testing.T) {
	for _, tt := range []struct {
		hevc    bool
		packets [][]byte
	}{
		{false, [][]byte{{0x7c, 0x45, 1}}},
		{false, [][]byte{{0x7c, 0x85, 1}, {0x7c, 0x85, 2}, {0x7c, 0x45, 3}}},
		{false, [][]byte{{24, 0, 3, 0x67, 1}}},
		{true, [][]byte{{98, 1, 0x93, 1}}},
		{true, [][]byte{{98, 1, 0x93, 1}, {98, 1, 0x54, 2}}},
		{true, [][]byte{{96, 1, 0, 2, 64, 1, 0}}},
	} {
		a := newRTPFrameAssembler(tt.hevc, 0)
		for i, p := range tt.packets {
			end := i == len(tt.packets)-1
			frames, pli := a.Push(makeSingleNAL(uint16(i), 1, end, p...), time.Time{})
			if len(frames) > 0 || pli != end || end && a.Buffered() != 0 {
				t.Fatalf("invalid packets=%x pli=%t frames=%d", tt.packets, pli, len(frames))
			}
		}
		frames, pli := a.Push(makeSingleNAL(uint16(len(tt.packets)), 2, true, 0x26, 1), time.Time{})
		if pli || len(frames) != 1 {
			t.Fatalf("did not recover from %x", tt.packets)
		}
	}
}

// This is accelerated packet replay. No decoder, live network, or wall-clock soak.
func TestRTPImpairedReplay(t *testing.T) {
	seconds := 120
	if os.Getenv("XDESK_LONG_REPLAY") == "1" {
		seconds = 7200
	}
	for _, pct := range []int{0, 1, 5} {
		t.Run(fmt.Sprintf("loss%d", pct), func(t *testing.T) {
			rng := rand.New(rand.NewSource(604))
			asm := newRTPFrameAssembler(false, 30*time.Millisecond)
			start := time.Unix(1000, 0)
			const fps = 60
			count := seconds * fps
			last, received, lost, requests, peak, maxGap := -1, 0, 0, 0, 0, 0
			var seq uint16 = 65510
			for n := 0; n < count; n++ {
				ts := uint32(0xffff0000 + uint64(n)*1500)
				// A fixed 50 ms one-way offset plus jitter. Arrival times stay monotonic.
				now := start.Add(time.Duration(n)*time.Second/fps + 50*time.Millisecond + time.Duration(rng.Intn(9)-4)*time.Millisecond)
				order := [3]int{0, 1, 2}
				if rng.Intn(4) == 0 {
					order[1], order[2] = 2, 1
				}
				for i, frag := range order {
					if rng.Intn(100) < pct && n > 0 && n < count-6 {
						lost++
						continue
					}
					header := [3]byte{0x81, 0x01, 0x41}
					pkt := makeFUA(seq+uint16(frag), ts, frag == 2, 0x7c, header[frag], byte(n>>16), byte(n>>8), byte(n))
					output, pli := asm.Push(pkt, now.Add(time.Duration(i)*time.Millisecond))
					if pli {
						requests++
					}
					peak = max(peak, asm.Buffered())
					for _, frame := range output {
						if len(frame) != 14 || !bytes.Equal(frame[5:8], frame[8:11]) || !bytes.Equal(frame[5:8], frame[11:]) {
							t.Fatalf("mixed fragments at %d", n)
						}
						id := int(frame[5])<<16 | int(frame[6])<<8 | int(frame[7])
						if id <= last || id > n {
							t.Fatalf("non-monotonic frame %d after %d at %d", id, last, n)
						}
						maxGap = max(maxGap, id-last-1)
						last = id
						received++
					}
				}
				seq += 3
			}
			t.Logf("virtual seconds=%d input=%d lost packets=%d assembled=%d refresh signals=%d max buffered packets=%d max missing frames=%d", seconds, count, lost, received, requests, peak, maxGap)
			if last != count-1 || asm.Buffered() != 0 || peak > 32 || maxGap > 20 ||
				(pct == 0 && (received != count || requests != 0)) || (pct > 0 && (requests == 0 || received < count*75/100)) {
				t.Fatalf("replay failed to recover: last=%d pending=%d", last, asm.Buffered())
			}
		})
	}
}
