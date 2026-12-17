package viewer

import (
	"github.com/pion/opus"
	"testing"
	"time"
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
