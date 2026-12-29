package viewer

import (
	"os"
	"testing"
	"unsafe"
)

func initWinTestRenderer(t *testing.T, r *winRenderer) {
	t.Helper()
	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if err := checkHR("CoInitializeEx", hr); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { procCoUninitialize.Call() })
	hr, _, _ = procMFStartup.Call(0x00020070, 0)
	if err := checkHR("MFStartup", hr); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { procMFShutdown.Call() })
	t.Cleanup(r.releaseAll)
	if err := r.initD3D11(); err != nil {
		t.Fatal(err)
	}
}

// Feed a real system-memory IMFSample directly to D3D11, independent of
// which decoder or GPU a remote stream would negotiate.
func TestWinSystemMemoryNV12Presentation(t *testing.T) {
	if os.Getenv("XDESK_TEST_WINDOWS_VISUAL") != "1" {
		t.Skip("set XDESK_TEST_WINDOWS_VISUAL=1 on a Windows desktop")
	}
	const w, h = 320, 180
	r := &winRenderer{hwnd: newWinPopupTestWindow(t), wantW: w, wantH: h, codedW: w, codedH: h}
	initWinTestRenderer(t, r)
	var sample, buf *comObj
	hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample)))
	if err := checkHR("MFCreateSample", hr); err != nil {
		t.Fatal(err)
	}
	defer sample.release()
	const size = w * h * 3 / 2
	hr, _, _ = procMFCreateMemoryBuffer.Call(size, uintptr(unsafe.Pointer(&buf)))
	if err := checkHR("MFCreateMemoryBuffer", hr); err != nil {
		t.Fatal(err)
	}
	defer buf.release()
	var ptr *byte
	if err := buf.invoke("Lock", 3, unsafe.Pointer(&ptr), 0, 0); err != nil {
		t.Fatal(err)
	}
	pixels := unsafe.Slice(ptr, size)
	for i := range pixels {
		pixels[i] = 128
	}
	buf.call(4)
	if err := buf.invoke("SetCurrentLength", 6, uint32(size)); err != nil {
		t.Fatal(err)
	}
	if err := sample.invoke("AddBuffer", 42, buf); err != nil {
		t.Fatal(err)
	}
	for range 16 {
		r.presentSample(sample)
	}
	if !r.useSW || r.useAYUV || r.presentedCount != 16 {
		t.Fatalf("system-memory NV12 frames presented: %d", r.presentedCount)
	}
}
