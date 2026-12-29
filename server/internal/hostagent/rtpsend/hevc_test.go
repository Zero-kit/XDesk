package rtpsend

import (
	"bytes"
	"testing"
)

func TestH265PayloaderSingleAndFragmented(t *testing.T) {
	p := &H265Payloader{}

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

func BenchmarkHEVCFrame(b *testing.B) {
	payload := append([]byte{0, 0, 0, 1, 2, 1}, bytes.Repeat([]byte{0x5a}, 24<<10)...)
	p := &H265Payloader{}
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	for b.Loop() {
		if packets := p.Payload(1188, payload); len(packets) != 21 {
			b.Fatalf("got %d packets", len(packets))
		}
	}
}
