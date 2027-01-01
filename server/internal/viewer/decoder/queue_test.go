package decoder

import (
	"testing"

	"xdesk/server/internal/stream"
)

func TestMissingReferenceRequiresFreshKeyAndPreservesOriginal(t *testing.T) {
	q := New[int](1)
	data := []byte{0, 0, 1, 0x65, 9}
	if n, refresh := q.Push(1, data, "H.264", false); n != 0 || refresh {
		t.Fatal("unexpected initial drop")
	}
	data[4] = 1
	if n, refresh := q.Push(1, []byte{0, 0, 1, 0x61, 1}, "H.264", false); n != 1 || !refresh {
		t.Fatal("failed to request refresh")
	}
	if f := <-q.Frames(); f.Data[4] != 9 || f.QueuedAt.IsZero() {
		t.Fatal("lost or mutated prefix")
	}
	if !q.WaitingForKey() {
		t.Fatal("draining cannot restore a lost reference")
	}
	if n, refresh := q.Push(1, data, "H.264", true); n != 0 || refresh || q.WaitingForKey() {
		t.Fatal("IDR did not restore the queue")
	}
	if f := <-q.Frames(); f.HDR10 {
		t.Fatal("AVC is not HDR10")
	}
}

func TestQueueChargesBacklogOnlyToCurrentDecoder(t *testing.T) {
	q := New[int](2)
	idr := []byte{0, 0, 1, 0x65, 9}
	q.Push(1, idr, "H.264", false)
	q.Push(1, idr, "H.264", false)
	if n, refresh := q.Push(1, idr, "H.264", false); n != 2 || refresh {
		t.Fatal("missing overflow")
	}
	if n, refresh := q.Push(2, idr, "H.264", false); n != 0 || refresh || len(q.Frames()) != 1 {
		t.Fatal("wrong handover accounting")
	}
	if f := <-q.Frames(); f.Owner != 2 {
		t.Fatal("old route survived handover")
	}
}

func TestWindowsBurstPreservesReferences(t *testing.T) {
	for _, codec := range []string{"H.264", "H.265"} {
		t.Run(codec, func(t *testing.T) {
			q := NewWindows[int]()
			key, delta := byte(0x65), byte(0x61)
			if codec == "H.265" {
				key, delta = 38, 2
			}
			frame := func(kind byte, i int) []byte { return []byte{0, 0, 1, kind, 1, byte(i)} }
			for i := 0; i < 12; i++ {
				kind := delta
				if i == 0 {
					kind = key
				}
				if n, refresh := q.Push(1, frame(kind, i), codec, false); n != 0 || refresh {
					t.Fatalf("lost frame %d during burst", i)
				}
			}
			if n, refresh := q.Push(1, frame(delta, 12), codec, false); n != 1 || !refresh {
				t.Fatal("unbounded queue or silent reference loss")
			}
			for i := 0; i < 12; i++ {
				f := <-q.Frames()
				if f.Data[5] != byte(i) {
					t.Fatal("reference order changed")
				}
			}
			if n, refresh := q.Push(1, frame(delta, 13), codec, false); n != 1 || !refresh {
				t.Fatal("lost dependency ignored")
			}
			q.Push(1, frame(key, 14), codec, false)
			q.Push(1, frame(delta, 15), codec, false)
			if n, refresh := q.Push(2, frame(key, 16), codec, false); n != 0 || refresh || len(q.Frames()) != 1 || (<-q.Frames()).Owner != 2 {
				t.Fatal("stale frame after promotion")
			}
		})
	}
}

func TestWindowsBurstByteBudget(t *testing.T) {
	q := NewWindows[int]()
	key := []byte{0, 0, 1, 0x65, 1}
	delta := []byte{0, 0, 1, 0x61, 1}
	q.Push(1, key, "H.264", false)
	q.Push(1, delta, "H.264", false)
	// Model the size of a large keyframe without allocating its payload.
	q.sizes[0] = stream.MaxVideoFrameSize - len(delta)
	if !q.full(1) {
		t.Fatal("exceeded compressed byte limit")
	}
	<-q.Frames()
	if n, refresh := q.Push(1, delta, "H.264", false); n != 0 || refresh {
		t.Fatal("drained keyframe still counted")
	}
	q.sizes[0] = stream.MaxVideoFrameSize - len(delta)
	if n, refresh := q.Push(1, key, "H.264", false); n != 2 || refresh || len(q.sizes) != 1 || q.sizes[0] != len(key) {
		t.Fatal("IDR did not reclaim the byte budget")
	}
}

func TestWindowsBurstOversizedKey(t *testing.T) {
	q := NewWindows[int]()
	key := []byte{0, 0, 1, 0x65, 1}
	q.Push(1, key, "H.264", false)
	large := make([]byte, stream.MaxVideoFrameSize+1)
	copy(large, key)
	if n, refresh := q.Push(1, large, "H.264", false); n != 1 || !refresh || !q.WaitingForKey() {
		t.Fatal("oversized key bypassed the queue budget")
	}
	if len(q.Frames()) != 1 || len((<-q.Frames()).Data) != len(key) {
		t.Fatal("oversized key displaced the intact prefix")
	}
	if n, refresh := q.Push(1, key, "H.264", false); n != 0 || refresh || q.WaitingForKey() {
		t.Fatal("valid key did not recover the queue")
	}
}

func TestWindowsBurstPacingFallback(t *testing.T) {
	q := NewWindows[int]()
	key := []byte{0, 0, 1, 0x65, 1}
	delta := []byte{0, 0, 1, 0x61, 2}
	q.Push(1, key, "H.264", false)
	for range 5 {
		q.Push(1, delta, "H.264", false)
	}
	q.SetWindowsPacing(false)
	if n, refresh := q.Push(1, delta, "H.264", false); n != 1 || !refresh || len(q.Frames()) != 6 {
		t.Fatal("fallback extended or lost the intact backlog")
	}
	if n, refresh := q.Push(1, key, "H.264", false); n != 6 || refresh {
		t.Fatal("new key did not replace backlog")
	}
	for range 2 {
		q.Push(1, delta, "H.264", false)
	}
	if n, refresh := q.Push(1, delta, "H.264", false); n != 1 || !refresh || len(q.Frames()) != 3 {
		t.Fatal("immediate presentation needs a three-frame limit")
	}
	q.SetWindowsPacing(true)
	q.Push(1, key, "H.264", false)
	for range 11 {
		if n, refresh := q.Push(1, delta, "H.264", false); n != 0 || refresh {
			t.Fatal("device recovery did not restore burst capacity")
		}
	}
}
