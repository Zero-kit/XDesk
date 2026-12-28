//go:build darwin && cgo

package hostagent

import (
	"context"
	"testing"
	"unsafe"
)

func TestVideoToolboxQueueWaitsForDecodableFrame(t *testing.T) {
	// Handle zero is reserved. No ScreenCaptureKit instance is created.
	target := &macCaptureTarget{ctx: context.Background(), output: encoderOutputQueue[macEncodedFrame]{
		frames: make(chan macEncodedFrame, 1), meter: &captureCounters{},
	}}
	macCaptureTargets.Store(uint64(0), target)
	defer macCaptureTargets.Delete(uint64(0))
	delta := []byte{0, 0, 1, 0x41, 1}
	push := func() { xdeskOnEncodedH264(0, unsafe.Pointer(&delta[0]), 5, 0, 0) }
	push()
	push()
	<-target.output.frames
	push()
	bare := []byte{0, 0, 1, 0x65, 1}
	xdeskOnEncodedH264(0, unsafe.Pointer(&bare[0]), 5, 1, 0)
	if got := target.output.meter.overflows.Load(); got != 1 {
		t.Fatalf("one interrupted reference chain counted as %d overflows", got)
	}
	if !target.output.waitKey || len(target.output.frames) != 0 {
		t.Fatal("forwarded an undecodable picture after an overflow")
	}
	idr := []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 1}
	xdeskOnEncodedH264(0, unsafe.Pointer(&idr[0]), 15, 1, 0)
	clear(idr)
	if target.output.waitKey || len(target.output.frames) != 1 || !decoderReady((<-target.output.frames).data, false) {
		t.Fatal("recovery did not retain an independent copy of the full IDR")
	}
	push()
	if len(target.output.frames) != 1 {
		t.Fatal("normal delivery did not resume")
	}
}
