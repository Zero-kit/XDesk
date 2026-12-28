package viewer

import (
	"bytes"
	"testing"
	"time"

	"github.com/pion/rtp"
)

func BenchmarkReassembleVideo(b *testing.B) {
	for _, tc := range []struct {
		name      string
		hevc      bool
		fragments int
	}{
		{"H264-24KiB", false, 24}, {"H265-24KiB", true, 24}, {"H265-256KiB", true, 256},
	} {
		b.Run(tc.name, func(b *testing.B) {
			asm := newRTPFrameAssembler(tc.hevc, 30*time.Millisecond)
			pkts := make([]rtp.Packet, tc.fragments)
			head := 5
			if tc.hevc {
				head = 6
			}
			for i := range pkts {
				hdr := []byte{0x7c, 0x05}
				if tc.hevc {
					hdr = []byte{0x62, 0x01, 0x13}
				}
				if i == 0 {
					hdr[len(hdr)-1] |= 0x80
				}
				if i == len(pkts)-1 {
					hdr[len(hdr)-1] |= 0x40
					pkts[i].Marker = true
				}
				pkts[i].Payload = append(hdr, bytes.Repeat([]byte{0x5a}, 1024)...)
			}
			now := time.Unix(123, 0)
			seq := uint16(0)
			b.SetBytes(int64(1024 * len(pkts)))
			b.ReportAllocs()
			for b.Loop() {
				for i := range pkts {
					pkts[i].SequenceNumber = seq
					seq++
					frames, pli := asm.Push(&pkts[i], now)
					if pli || (pkts[i].Marker && (len(frames) != 1 || len(frames[0]) != head+1024*len(pkts))) {
						b.Fatal("invalid assembled frame")
					}
				}
			}
		})
	}
}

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
