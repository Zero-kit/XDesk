package hostagent

import (
	"bytes"
	"testing"
)

func BenchmarkHEVCFrame(b *testing.B) {
	payload := append([]byte{0, 0, 0, 1, 2, 1}, bytes.Repeat([]byte{0x5a}, 24<<10)...)
	p := &h265Payloader{}
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	for b.Loop() {
		if packets := p.Payload(1188, payload); len(packets) != 21 {
			b.Fatalf("got %d packets", len(packets))
		}
	}
}

func BenchmarkRTCRecovery(b *testing.B) {
	payload := append([]byte{0, 0, 0, 1, 0x41}, bytes.Repeat([]byte{0x5a}, 24<<10)...)
	q := &rtcVideoQueue{wake: make(chan struct{}, 1), waitKey: true}
	b.ReportAllocs()
	for b.Loop() {
		q.enqueueTracked(payload, false, nil)
	}
	if !q.waitKey || len(q.frames) != 0 {
		b.Fatal("dependent frame enqueued during recovery")
	}
}
