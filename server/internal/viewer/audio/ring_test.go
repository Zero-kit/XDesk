package audio

import (
	"slices"
	"testing"
)

func TestPCMRingDropsOldestAndResets(t *testing.T) {
	r := newPCMRing(6)
	read := func(want ...int16) {
		t.Helper()
		dst := make([]int16, max(1, len(want)))
		n := r.popInto(dst)
		if !slices.Equal(dst[:n], want) {
			t.Fatalf("read %v, want %v", dst[:n], want)
		}
	}
	r.push([]int16{1, 2, 3, 4})
	read(1, 2)
	r.push([]int16{5, 6, 7, 8})
	r.push([]int16{9, 10})
	read(5, 6, 7, 8, 9, 10)
	read()
	r.push([]int16{11, 12})
	r.push([]int16{13, 14, 15, 16, 17, 18, 19, 20})
	read(15, 16)
	r.reset()
	read()
}
