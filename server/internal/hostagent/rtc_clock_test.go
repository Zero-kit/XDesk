package hostagent

import (
	"bytes"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/adaptation"
)

func TestMediaClockResumesWithoutBacklog(t *testing.T) {
	base := time.Unix(42, 0)
	v := mediaClock{rate: 90000}
	if v.advance(base) != 0 || v.advance(base.Add(time.Second)) != 90000 || v.advance(base.Add(time.Second+time.Second/60)) != 1499 {
		t.Fatal("idle frame did not advance by its true duration")
	}
	for i := 2; i <= 60; i++ {
		v.advance(base.Add(time.Second + time.Duration(i)*time.Second/60))
	}
	if v.ticks != 180000 {
		t.Fatal("cumulative rounding error", v.ticks)
	}
	a := mediaClock{rate: 48000}
	if a.advance(base) != 0 || a.advance(base) != 960 || a.advance(base.Add(time.Second)) != 47040 {
		t.Fatal("Opus packet clock failed")
	}
}

func TestRTCMediaClockIgnoresSamplesBeforeOrigin(t *testing.T) {
	start := time.Unix(42, 0)
	v := mediaClock{rate: 90000}
	v.advance(start)
	if step := v.advance(start.Add(-time.Millisecond)); step != 1 {
		t.Fatalf("earlier timestamp moved clock by %d ticks", step)
	}
	if step := v.advance(start.Add(20 * time.Millisecond)); step != 1799 || v.ticks != 1800 {
		t.Fatalf("clock failed to recover from an earlier timestamp: delta=%d now=%d", step, v.ticks)
	}
}

func TestRTCAudioClockLimitsLeadAndLag(t *testing.T) {
	base := time.Unix(42, 0)
	a := mediaClock{rate: 48000}
	a.advance(base)
	for range 4 {
		if step := a.advance(base); step != 960 {
			t.Fatalf("expected a 20 ms increment within the burst window, got %d", step)
		}
	}
	if step := a.advance(base); step != 1 {
		t.Fatalf("audio advanced by %d despite reaching the lead limit", step)
	}
	if step := a.advance(base.Add(time.Second)); step != 48000-3841 {
		t.Fatalf("audio did not catch up after an idle gap: %d", step)
	}
}

func TestH265PayloaderSingleAndFragmented(t *testing.T) {
	p := &h265Payloader{}

	// Small single NAL unit (HEVC IDR_W_RADL type 19 -> header byte0 = 19<<1 = 0x26, byte1 = 0x01)
	smallNAL := append([]byte{0x26, 0x01}, bytes.Repeat([]byte{0xAB}, 64)...)
	annexSmall := append([]byte{0x00, 0x00, 0x00, 0x01}, smallNAL...)
	pkts := p.Payload(1024, annexSmall)
	clear(annexSmall) // Capture memory may be reused while NACKs are still pending.
	if len(pkts) != 1 {
		t.Fatalf("expected 1 single-NAL packet, got %d", len(pkts))
	}
	if !bytes.Equal(pkts[0], smallNAL) {
		t.Fatalf("single-NAL payload mismatch")
	}

	// Large NAL unit fragmented into RFC 7798 FU (type 49) packets; verify exact RFC 7798 reassembly.
	largeNAL := append([]byte{0x26, 0x01}, bytes.Repeat([]byte{0x5A, 0xA5}, 70000)...)
	annexLarge := append([]byte{0x00, 0x00, 0x00, 0x01}, largeNAL...)
	frags := p.Payload(1024, annexLarge)
	clear(annexLarge)
	if len(frags) < 3 {
		t.Fatalf("expected >=3 FU fragments, got %d", len(frags))
	}
	var rebuilt []byte
	for i, frag := range frags {
		if len(frag) > 1024 || len(frag) < 3 || cap(frag) != len(frag) {
			t.Fatalf("fragment %d invalid length: %d", i, len(frag))
		}
		nalType := (frag[0] >> 1) & 0x3F
		if nalType != 49 {
			t.Fatalf("fragment %d expected FU type 49, got %d", i, nalType)
		}
		fuHdr := frag[2]
		isStart := (fuHdr & 0x80) != 0
		isEnd := (fuHdr & 0x40) != 0
		origType := fuHdr & 0x3F
		if i == 0 {
			if !isStart || isEnd {
				t.Fatalf("first fragment must have S=1 E=0")
			}
			hdr0 := (frag[0] & 0x81) | (origType << 1)
			rebuilt = append(rebuilt, hdr0, frag[1])
		} else if i == len(frags)-1 {
			if isStart || !isEnd {
				t.Fatalf("last fragment must have S=0 E=1")
			}
		} else if isStart || isEnd {
			t.Fatalf("middle fragment %d must have S=0 E=0", i)
		}
		rebuilt = append(rebuilt, frag[3:]...)
	}
	if !bytes.Equal(rebuilt, largeNAL) {
		t.Fatalf("reconstructed NAL mismatch: got %d bytes, want %d bytes", len(rebuilt), len(largeNAL))
	}
}

func TestHostABRSingleLoopTelemetryAndToggle(t *testing.T) {
	abr := adaptation.New(12000)
	now := time.Now()

	abr.ObserveTelemetry(50, 0, 0, now.Add(-time.Second))
	// Single bad sample should not immediately drop (requires 2-second streak).
	if _, ok := abr.ObserveTelemetry(180, 0, 0, now); ok {
		t.Fatalf("expected no drop on first bad sample")
	}
	next, ok := abr.ObserveTelemetry(180, 0, 0, now.Add(1*time.Second))
	if !ok || next >= 12000 {
		t.Fatalf("expected bitrate drop on sustained RTT growth, got next=%d ok=%v", next, ok)
	}

	// Disabling ABR restores ceiling bitrate and suppresses further telemetry adjustments.
	restored, ok := abr.SetEnabled(false)
	if !ok || restored != 12000 {
		t.Fatalf("expected ceiling restore to 12000 when disabling ABR, got %d ok=%v", restored, ok)
	}
	if _, ok := abr.ObserveTelemetry(250, 10, 5, now.Add(5*time.Second)); ok {
		t.Fatalf("expected no ABR adjustment while disabled")
	}
}
