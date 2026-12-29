package input

import (
	"image"
	"testing"
	"time"
)

func TestWaylandCursorHiddenMotion(t *testing.T) {
	var f WaylandFilter
	var d SmartMouseDetector
	var motion WaylandMotion
	start := time.Now()
	hidden := Observation{CursorSample: CursorSample{X: 4, Y: 5}, Bounds: image.Rect(0, 0, 20, 20)}
	visible := hidden
	visible.CursorShowing = true
	observe := func(s Observation, ms int64) bool {
		o := f.Observe(s, start.Add(time.Duration(ms)*time.Millisecond), motion.sequence.Load())
		o.RecentlyTyped = true
		state, _ := d.Observe(o, ms)
		return state.Locked
	}
	motion.Record('A', .3, .5)
	motion.Record('A', .3, .5)
	if observe(hidden, 0) {
		t.Fatal("missing initial sprite or repeated absolute click forced a lock")
	}
	motion.Record('A', .35, .5)
	if !observe(hidden, 8) {
		t.Fatal("motion with fixed hidden pointer and WASD did not lock")
	}
	missing := Observation{Missing: true}
	if !observe(missing, 16) || !observe(missing, 56) {
		t.Fatal("one missing cursor frame released a game lock")
	}
	motion.Record('R', 30, 0)
	if !observe(visible, 64) || observe(visible, 104) {
		t.Fatal("explicit visible cursor must unlock after debounce despite relative input")
	}
	if observe(missing, 110) {
		t.Fatal("missing data created a lock")
	}
	if !f.Observe(missing, start.Add(3*time.Second), 0).Lost {
		t.Fatal("metadata timeout left overlay enabled")
	}
	if f.Observe(Observation{}, start.Add(4*time.Second), 0).Lost {
		t.Fatal("outside pointer treated as failed metadata")
	}
}

func TestWaylandCursorNoPositionAfterMotion(t *testing.T) {
	var f WaylandFilter
	start := time.Now()
	for _, ms := range []int{0, 4000, 8100} {
		if f.Observe(Observation{}, start.Add(time.Duration(ms)*time.Millisecond), 0).Lost {
			t.Fatal("idle pointer outside the output cannot prove a failed grant")
		}
	}
	if f.Observe(Observation{}, start.Add(9*time.Second), 1).Lost {
		t.Fatal("motion must wait for a new metadata sample")
	}
	if !f.Observe(Observation{}, start.Add(11*time.Second), 2).Lost {
		t.Fatal("never received a valid pointer after motion, expected fallback")
	}
}
