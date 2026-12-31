//go:build windows

package decoder

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	"xdesk/server/internal/wincom"
)

func TestMediaFoundationEventWake(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := wincom.Initialize(); err != nil {
		t.Fatal(err)
	}
	defer wincom.Uninitialize.Call()
	hr, _, _ := mfplatDLL.NewProc("MFStartup").Call(0x00020070, 0)
	if err := wincom.CheckHR("MFStartup", hr); err != nil {
		t.Fatal(err)
	}
	defer mfplatDLL.NewProc("MFShutdown").Call()
	var queue *wincom.Object
	hr, _, _ = mfplatDLL.NewProc("MFCreateEventQueue").Call(uintptr(unsafe.Pointer(&queue)))
	if err := wincom.CheckHR("MFCreateEventQueue", hr); err != nil {
		t.Fatal(err)
	}
	defer queue.Release()
	defer queue.Call(9) // IMFMediaEventQueue::Shutdown
	callback := newMFTEventCallback(queue)
	defer callback.stop()
	var extendedType wincom.GUID
	var empty [3]uint64 // VT_EMPTY PROPVARIANT
	for _, want := range []uint32{TransformNeedInput, TransformHaveOutput} {
		if err := callback.arm(); err != nil {
			t.Fatal(err)
		}
		if err := queue.Invoke("QueueEventParamVar", 7, want, unsafe.Pointer(&extendedType), 0, unsafe.Pointer(&empty)); err != nil {
			t.Fatal(err)
		}
		select {
		case <-callback.ready:
		case <-time.After(5 * time.Second):
			t.Fatal("Media Foundation callback did not wake")
		}
		if got, err, ok := callback.next(); got != want || err != nil || !ok {
			t.Fatalf("next event = (%d, %v, %t), want %d", got, err, ok, want)
		}
	}
	// Shutdown must release a subscriber even when there is no further event.
	if err := callback.arm(); err != nil {
		t.Fatal(err)
	}
}
