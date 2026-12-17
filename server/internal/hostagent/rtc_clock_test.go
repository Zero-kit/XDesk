package hostagent

import (
	"testing"
	"time"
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
