package viewer

import (
	"bytes"
	"testing"
)

func TestRelayVideoFrameView(t *testing.T) {
	for flags, want := range map[byte]string{0: "H.264", 2: "H.265", 4: "AV1"} {
		data := make([]byte, 8, 120)
		data[0], data[1], data[6], data[7] = 1, flags, 33, 55
		frame, codec := relayVideoFrame(data)
		if codec != want || !bytes.Equal(frame, []byte{33, 55}) || &frame[0] != &data[6] || cap(frame) != 2 {
			t.Fatalf("invalid relay view: %s %v", codec, frame)
		}
		if frame, _ := relayVideoFrame(data[:6]); len(frame) != 0 {
			t.Fatal("accepted empty video")
		}
	}
}

func BenchmarkRelayVideoFrame(b *testing.B) {
	data := make([]byte, 6+256<<10)
	data[0] = 1
	b.ReportAllocs()
	for b.Loop() {
		frame, _ := relayVideoFrame(data)
		if len(frame) != 256<<10 {
			b.Fatal("truncated frame")
		}
	}
}
