package viewer

import (
	"testing"
	"time"
)

func TestVideoWatch(t *testing.T) {
	var w videoWatch
	start := time.Now()
	at := func(n int) time.Time { return start.Add(time.Duration(n) * time.Second) }
	w.start(start)
	for _, step := range [][2]int{{2, 0}, {3, 1}, {4, 0}, {6, 2}, {10, 3}, {11, 0}} {
		if got := w.next(at(step[0])); got != step[1] {
			t.Fatalf("step %v got %v", step, got)
		}
	}
	if !w.show(at(12)) || w.show(at(13)) {
		t.Fatal("incorrect presentation transition")
	}
	w.demandOnly = true
	if w.next(at(60)) != 0 {
		t.Fatal("static desktop triggered reconnect")
	}
	w.packet(at(60))
	w.packet(at(62))
	if w.next(at(63)) != 1 {
		t.Fatal("packets concealed stalled decoder")
	}
	w.reset()
	if w.next(at(90)) != 0 {
		t.Fatal("old timer leaked")
	}
}
