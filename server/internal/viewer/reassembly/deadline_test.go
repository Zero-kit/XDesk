package reassembly

import (
	"bytes"
	"testing"
	"time"
)

func TestRTPDeadlineFollowsGapAndProgress(t *testing.T) {
	now := time.Unix(1000, 0)
	wait := 90 * time.Millisecond
	a := newRTPFrameAssembler(false, wait)
	a.Push(makeFUA(65534, 1, false, 0x7c, 0x81, 1), now)
	a.Push(makeFUA(65535, 1, false, 0x7c, 0x01, 2), now.Add(wait/2))
	if _, pli := a.DrainReady(now.Add(wait)); pli {
		t.Fatal("dropped a frame that was still arriving")
	}
	gap := now.Add(wait)
	tail := makeFUA(1, 1, true, 0x7c, 0x41, 4)
	a.Push(tail, gap)
	a.Push(tail, gap.Add(wait/2))
	if got := a.Deadline(); got != gap.Add(wait) {
		t.Fatalf("duplicate shifted deadline to %v", got)
	}
	if _, pli := a.DrainReady(gap.Add(wait)); !pli || !a.Deadline().IsZero() {
		t.Fatal("missing middle fragment never expired")
	}
}

func TestRTPDeadlineCountsRepairAsTailProgress(t *testing.T) {
	start := time.Unix(1000, 0)
	wait := 30 * time.Millisecond
	a := newRTPFrameAssembler(false, wait)
	a.Push(makeFUA(1, 1, false, 0x7c, 0x81, 1), start)
	tail := makeFUA(3, 1, false, 0x7c, 0x01, 3)
	a.Push(tail, start.Add(time.Millisecond))
	repair := start.Add(28 * time.Millisecond)
	a.Push(makeFUA(2, 1, false, 0x7c, 0x01, 2), repair)
	a.Push(tail, start.Add(29*time.Millisecond)) // duplicate is not progress
	if got := a.Deadline(); got != repair.Add(wait) {
		t.Fatalf("tail deadline measured from %v instead of the repair", got.Add(-wait).Sub(start))
	}
	if _, pli := a.DrainReady(start.Add(31 * time.Millisecond)); pli {
		t.Fatal("abandoned a newly repaired frame at its old gap deadline")
	}
	frames, pli := a.Push(makeFUA(4, 1, true, 0x7c, 0x41, 4), start.Add(33*time.Millisecond))
	if pli || len(frames) != 1 || !bytes.Equal(frames[0], []byte{0, 0, 0, 1, 0x61, 1, 2, 3, 4}) {
		t.Fatalf("frames=%x pli=%t", frames, pli)
	}
}

func TestRTPDeadlineCancelsDeferredPLIOnKeyframe(t *testing.T) {
	now := time.Unix(1000, 0)
	f := videoFeedback{}
	if !f.request(now, true, nil, "H.264") || f.request(now.Add(time.Millisecond), true, nil, "H.264") {
		t.Fatal("PLI cooldown did not coalesce loss")
	}
	if want := now.Add(350 * time.Millisecond); f.deadline(time.Time{}) != want {
		t.Fatal("deferred PLI not armed")
	}
	key := []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 1}
	if f.request(now.Add(20*time.Millisecond), false, [][]byte{key}, "H.264") || !f.deadline(time.Time{}).IsZero() {
		t.Fatal("complete keyframe must suppress redundant PLI")
	}
}
