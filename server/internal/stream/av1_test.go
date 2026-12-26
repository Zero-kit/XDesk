package stream

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestAV1Config(t *testing.T) {
	for _, tc := range []struct {
		sequence string
		w, h     int
		level    byte
	}{
		{"0a0e0000004eabbfc37009c040404051", 1920, 1080, 9},
		{"0a1f0400000004000000f38c0000000400800011802155dfe1b804e02020202880", 1920, 1080, 8}, // timing, decoder model and delay
		{"0a0f0000006eefbfe1bc02701010101440", 3840, 2160, 13},
	} {
		seq, err := hex.DecodeString(tc.sequence)
		if err != nil {
			t.Fatal(err)
		}
		au := append([]byte{0x12, 0}, seq...)
		au = append(au, 0x32, 1, 0x10)
		w, h, record, ok := AV1Config(au)
		if !ok || w != tc.w || h != tc.h || !bytes.Equal(record, append([]byte{0x81, tc.level, 0x8e, 0}, seq...)) {
			t.Fatalf("%x: got %dx%d %x, ok=%v", seq, w, h, record, ok)
		}
		for i := 2; i < len(seq); i++ {
			seq[1] = byte(i - 2)
			if _, _, _, ok := AV1Config(seq[:i]); ok {
				t.Fatalf("accepted truncated %x", seq[:i])
			}
		}
	}
	for name, sequence := range map[string]string{
		"10bit":           "0a0e00000046abbfc37009c140404051",
		"high profile":    "0a0e2000004eabbfc37009c040404051",
		"PQ":              "0a0e0000004eabbfc37009c040440051",
		"HLG":             "0a0e0000004eabbfc37009c040448051",
		"reserved level":  "0a0e00000056abbfc37009c040404051",
		"unbounded level": "0a0e000000feabbfc37009c040404051",
		"4K at level 4.0": "0a0f00000046efbfe1bc02701010101440",
		"no trailing bit": "0a0e0000004eabbfc37009c040404050",
	} {
		seq, err := hex.DecodeString(sequence)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, ok := AV1Config(seq); ok {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestAV1RTPAggregation(t *testing.T) {
	want := []byte{10, 1, 0x10, 0x32, 1, 0x10}
	for _, packet := range [][]byte{
		{0x28, 2, 8, 0x10, 0x30, 0x10},
		{0x08, 2, 8, 0x10, 2, 0x30, 0x10},
		{0x28, 3, 10, 1, 0x10, 0x32, 1, 0x10},
	} {
		var a AV1RTPAssembler
		out, ok := a.Append(nil, packet, true)
		if !ok || !bytes.Equal(out, want) || !AV1DecoderReady(out) {
			t.Errorf("got %x (%v) from %x", out, ok, packet)
		}
	}
	for _, packet := range [][]byte{
		{0x90, 0x30, 0x10}, {0x50, 0x30, 0x10}, {0x10, 0x32, 5, 0x10},
		{0x20, 2, 8, 0}, {0x08, 255, 255, 255, 255, 255, 255, 255, 255, 0},
	} {
		var a AV1RTPAssembler
		if _, ok := a.Append(nil, packet, true); ok {
			t.Errorf("accepted malformed packet %x", packet)
		}
	}
}

func TestAV1RTPRoundTrip(t *testing.T) {
	key := append([]byte{10, 1, 0, 0x36, 0, 0x80, 0x10}, make([]byte, 2048)...)
	for _, mtu := range []uint16{4, 960, 1200, 4096} {
		packets := (AV1Payloader{}).Payload(mtu, append([]byte{0x12, 0}, key...))
		if len(packets) < 2 || packets[0][0]&8 == 0 {
			t.Fatal("missing sequence header")
		}
		var a AV1RTPAssembler
		var out []byte
		for i, p := range packets {
			var ok bool
			out, ok = a.Append(out, p, i == len(packets)-1)
			if !ok || len(p) > int(mtu) || cap(p) != len(p) {
				t.Fatalf("failed mtu %d fragment %d", mtu, i)
			}
		}
		if !bytes.Equal(out, key) || !AV1DecoderReady(out) {
			t.Fatalf("changed keyframe at MTU %d", mtu)
		}
	}
}

// A 24 KiB coded frame plus its sequence header. Include the allocation of
// the actual packets even though the caller can reuse the receive buffer.
func BenchmarkAV1RTP(b *testing.B) {
	key := append([]byte{10, 1, 0, 0x32, 0x80, 0xc0, 1}, make([]byte, 24<<10)...)
	const mtu = 1188
	b.Run("packetize", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(key)))
		for b.Loop() {
			if packets := (AV1Payloader{}).Payload(mtu, key); len(packets) != 22 {
				b.Fatalf("packets = %d", len(packets))
			}
		}
	})
	packets := (AV1Payloader{}).Payload(mtu, key)
	b.Run("reassemble", func(b *testing.B) {
		out := make([]byte, 0, len(key))
		b.ReportAllocs()
		b.SetBytes(int64(len(key)))
		for b.Loop() {
			var a AV1RTPAssembler
			out = out[:0]
			for i, packet := range packets {
				var ok bool
				out, ok = a.Append(out, packet, i == len(packets)-1)
				if !ok {
					b.Fatal("invalid packet")
				}
			}
		}
		if !bytes.Equal(out, key) {
			b.Fatal("changed frame")
		}
	})
}
