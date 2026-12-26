package stream

import (
	"bytes"
	"testing"
)

func BenchmarkDecoderReady(b *testing.B) {
	access := append([]byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 1}, bytes.Repeat([]byte{0x5a}, 256<<10)...)
	b.ReportAllocs()
	for b.Loop() {
		if !DecoderAccessUnitReady(access, false) {
			b.Fatal("random access unit rejected")
		}
	}
}

func TestAnnexBNALUs(t *testing.T) {
	stream := []byte{
		0x00, 0x00, 0x00, 0x01, 0x67, 0x42, 0x00, 0x1f,
		0x00, 0x00, 0x01, 0x68, 0xce, 0x3c, 0x80,
		0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84,
	}
	var nalus [][]byte
	for nalu := range AnnexBNALUs(stream) {
		nalus = append(nalus, nalu)
	}
	if len(nalus) != 3 {
		t.Fatalf("expected 3 NALUs, got %d", len(nalus))
	}
	if nalus[0][0] != 0x67 || nalus[1][0] != 0x68 || nalus[2][0] != 0x65 {
		t.Fatalf("unexpected NALU headers: %x %x %x", nalus[0][0], nalus[1][0], nalus[2][0])
	}
}

func TestAnnexBViewBounds(t *testing.T) {
	data := []byte{99, 0, 0, 1, 0, 0, 0, 1, 0x67, 0, 0, 3, 1, 0, 0, 1, 0x68, 5, 0, 0, 1}
	var views [][]byte
	for nalu := range AnnexBNALUs(data) {
		if len(nalu) != cap(nalu) {
			t.Fatalf("spare capacity on view %x", nalu)
		}
		views = append(views, nalu)
	}
	if len(views) != 2 || !bytes.Equal(views[0], data[8:13]) || !bytes.Equal(views[1], data[16:18]) || &views[0][0] != &data[8] {
		t.Fatalf("unexpected views %x", views)
	}
}

func TestDecoderReadyRequiresCompleteHeaders(t *testing.T) {
	for _, tt := range []struct {
		hevc    bool
		headers []byte
	}{
		{false, []byte{0x67, 0x68, 0x65}},
		{true, []byte{64, 66, 68, 38}},
	} {
		for truncated := -1; truncated < len(tt.headers); truncated++ {
			var frame []byte
			for i, h := range tt.headers {
				if i%2 == 0 {
					frame = append(frame, 0)
				}
				frame = append(frame, 0, 0, 1, h)
				if i != truncated {
					frame = append(frame, 1)
				}
			}
			if DecoderAccessUnitReady(frame, tt.hevc) != (truncated < 0) {
				t.Fatalf("hevc=%t truncated=%d frame=%x", tt.hevc, truncated, frame)
			}
		}
	}
}
