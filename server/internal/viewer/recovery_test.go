package viewer

import (
	"testing"
	"time"
)

func TestFreezeExcludesIdleDesktop(t *testing.T) {
	w := videoWatch{demandOnly: true}
	now := time.Now()
	w.show(now)
	now = now.Add(time.Minute)
	if w.freezeDuration(now) != 0 {
		t.Fatal("idle counted as frozen")
	}
	w.packet(now)
	w.show(now.Add(350 * time.Millisecond))
	if w.freezes != 1 || w.frozen != 350*time.Millisecond {
		t.Fatal("decoder freeze lost")
	}
}
