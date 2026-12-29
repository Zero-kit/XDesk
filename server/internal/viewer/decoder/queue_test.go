package decoder

import "testing"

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
