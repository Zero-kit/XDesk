package viewer

import (
	"strconv"
	"testing"
	"time"

	"github.com/pion/opus"
)

func TestAudioReorderLossMute(t *testing.T) {
	enc, err := opus.NewEncoder(opus.WithChannels(2), opus.WithBitrate(96000))
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 1275)
	n, err := enc.Encode(make([]byte, 3840), b)
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan int, 12)
	a := audioPlayback{enabled: true, play: func(data []int16) { out <- len(data) }}
	expect := func(size int) {
		t.Helper()
		select {
		case got := <-out:
			if got != size {
				t.Fatal(got, size)
			}
		case <-time.After(time.Second):
			t.Fatal("missing audio", size)
		}
	}
	a.sequenced(65534, b[:n])
	expect(1920)
	a.sequenced(0, b[:n])
	a.sequenced(65535, b[:n])
	expect(1920)
	expect(1920)
	if a.missing.Load() != 0 {
		t.Fatal("false loss")
	}
	a.sequenced(0, b[:n]) // duplicate
	a.sequenced(2, b[:n]) // missing 1
	expect(1920)
	expect(1920)
	if a.missing.Load() != 1 {
		t.Fatal("loss not reported")
	}
	a.sequenced(4, b[:n])
	a.set(false)
	expect(0)
	select {
	case <-out:
		t.Fatal("late audio after mute")
	case <-time.After(60 * time.Millisecond):
	}
	a.set(true)
	a.sequenced(100, b[:n])
	expect(1920)
}

func TestAudioPlaybackConcealsPreviousPacketDuration(t *testing.T) {
	enc, err := opus.NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	celt := make([]byte, 1275)
	n, err := enc.Encode(make([]byte, 1920), celt)
	if err != nil {
		t.Fatal(err)
	}
	celt = celt[:n]
	packed := []byte{celt[0] | 3, 3}
	for range 3 {
		packed = append(packed, celt[1:]...)
	}
	for _, tc := range []struct {
		ms         int
		packedCELT bool
	}{{10, false}, {40, false}, {60, false}, {60, true}} {
		name := strconv.Itoa(tc.ms) + "ms"
		if tc.packedCELT {
			name += "/CELT"
		}
		t.Run(name, func(t *testing.T) {
			var packet []byte
			switch {
			case tc.ms == 10:
				// A CELT-only 10 ms silence frame.
				packet = []byte{30 << 3, 0xff, 0xfe}
			case tc.packedCELT:
				packet = packed
			default:
				packet = make([]byte, 1275)
				n, err := enc.EncodeSILK(make([]int16, tc.ms*16), opus.BandwidthWideband, packet)
				if err != nil {
					t.Fatal(err)
				}
				packet = packet[:n]
			}
			out := make(chan int, 4)
			a := audioPlayback{enabled: true, play: func(pcm []int16) { out <- len(pcm) }}
			a.sequenced(1, packet)
			a.sequenced(3, packet)
			for i := range 3 {
				select {
				case got := <-out:
					if want := tc.ms * 48 * playbackChannels; got != want {
						t.Fatalf("output %d: got %d samples, want %d", i, got, want)
					}
				case <-time.After(time.Second):
					t.Fatalf("missing PCM output %d", i)
				}
			}
		})
	}
}
