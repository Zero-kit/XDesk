package viewer

import (
	"os"
	"testing"
	"unsafe"

	"xdesk/server/internal/wincom"
)

func initWinTestRenderer(t *testing.T, r *winRenderer) {
	t.Helper()
	if err := wincom.Initialize(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { wincom.Uninitialize.Call() })
	hr, _, _ := procMFStartup.Call(0x00020070, 0)
	if err := wincom.CheckHR("MFStartup", hr); err != nil {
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
	// Direct sample injection skips initMFT, which normally confirms NV12
	// from the negotiated output type before accepting system memory.
	r := &winRenderer{hwnd: newWinPopupTestWindow(t), wantW: w, wantH: h, codedW: w, codedH: h, swNV12: true}
	initWinTestRenderer(t, r)
	procMFCreateSample := mfplatDLL.NewProc("MFCreateSample")
	procMFCreateMemoryBuffer := mfplatDLL.NewProc("MFCreateMemoryBuffer")
	var sample, buf *wincom.Object
	hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample)))
	if err := wincom.CheckHR("MFCreateSample", hr); err != nil {
		t.Fatal(err)
	}
	defer sample.Release()
	const size = w * h * 3 / 2
	hr, _, _ = procMFCreateMemoryBuffer.Call(size, uintptr(unsafe.Pointer(&buf)))
	if err := wincom.CheckHR("MFCreateMemoryBuffer", hr); err != nil {
		t.Fatal(err)
	}
	defer buf.Release()
	var ptr *byte
	if err := buf.Invoke("Lock", 3, unsafe.Pointer(&ptr), 0, 0); err != nil {
		t.Fatal(err)
	}
	pixels := unsafe.Slice(ptr, size)
	for i := range pixels {
		pixels[i] = 128
	}
	buf.Call(4)
	if err := buf.Invoke("SetCurrentLength", 6, uint32(size)); err != nil {
		t.Fatal(err)
	}
	if err := sample.Invoke("AddBuffer", 42, buf); err != nil {
		t.Fatal(err)
	}
	for range 16 {
		r.presentSample(sample)
	}
	if r.mftOutputFailed || !r.useSW || r.useAYUV || r.presentedCount != 16 {
		t.Fatalf("system-memory NV12 frames presented: %d, failed=%t, sw=%t, ayuv=%t", r.presentedCount, r.mftOutputFailed, r.useSW, r.useAYUV)
	}
}
