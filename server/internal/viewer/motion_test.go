package viewer

import (
	"testing"
	"time"
)

func TestMotionProgress(t *testing.T) {
	for _, ms := range []int{motionControlMS, motionPanelMS, motionPressMS} {
		last := 0.0
		for i := -1; i <= ms+1; i++ {
			v := easedProgress(time.Duration(i)*time.Millisecond, ms)
			if v < last || v > 1 || (i <= 0 && v != 0) || (i >= ms && v != 1) {
				t.Fatalf("invalid progress at %d/%d: %f", i, ms, v)
			}
			last = v
		}
	}
}

func TestMotionReverse(t *testing.T) {
	start := time.Now()
	c := colorTransition{start, 0xff0000, 0x0000ff}
	now := start.Add(30 * time.Millisecond)
	middle := c.at(now)
	if middle == c.from || middle == c.to || middle&0xff00 != 0 {
		t.Fatalf("channels mixed: %x", middle)
	}
	reverse := colorTransition{now, middle, c.from}
	if reverse.at(now) != middle || reverse.at(now.Add(time.Second)) != c.from {
		t.Fatal("hover jumped on reversal")
	}
}
