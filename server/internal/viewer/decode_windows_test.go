package viewer

import (
	"os"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"xdesk/server/internal/diagnostics"
	"xdesk/server/internal/viewer/decoder"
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
	for _, mode := range []string{"0", "1"} {
		t.Run("pacing"+mode, func(t *testing.T) {
			t.Setenv("XDESK_WIN_PACING", mode)
			if mode == "0" && diagnostics.Value("XDESK_WIN_PACING") != "0" {
				if pacingFlags() != frameLatencyWaitable {
					t.Fatal("ordinary build allowed an environment override")
				}
				t.Skip("rebuild with -tags=xdesk_diagnostics to exercise the immediate fallback")
			}
			checkWinNV12(t, mode == "1")
		})
	}
}

func checkWinNV12(t *testing.T, paced bool) {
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
	if paced && r.pacer.handle == 0 {
		t.Skip("waitable swap chain unavailable")
	}
	flush := func() {
		if r.pacer.pending {
			select {
			case ok := <-r.pacer.wake:
				if !ok {
					t.Fatal("DXGI pacing timeout")
				}
				r.finishFrameWait(ok)
				r.flushPresentation()
			case <-time.After(time.Second):
				t.Fatal("last frame not presented")
			}
		}
	}
	start := time.Now()
	for i := range 16 {
		if i == 8 && !r.resizeBackBuffer(384, 216, false) {
			t.Fatal("resize failed")
		}
		r.presentSample(sample)
		flush()
	}
	t.Logf("paced=%t presented=%d resize=ok elapsed=%v", paced, r.presentedCount, time.Since(start))
	if r.mftOutputFailed || !r.useSW || r.useAYUV || r.presentedCount != 16 {
		t.Fatalf("system-memory NV12 frames presented: %d, failed=%t, sw=%t, ayuv=%t", r.presentedCount, r.mftOutputFailed, r.useSW, r.useAYUV)
	}
	if paced {
		for range 120 {
			r.presentSample(sample)
		}
		flush()
		t.Logf("burst=120 submitted=%d", r.presentedCount-16)
		if r.pacer.pending || r.pacer.handle == 0 || r.presentedCount <= 16 || r.mftOutputFailed {
			t.Fatal("burst did not drain")
		}
	}
}

func TestWinPacingRetriesTransientFailure(t *testing.T) {
	h, err := windows.CreateEvent(nil, 0, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := winRenderer{pacer: winPacer{handle: h, pending: true}, queue: decoder.NewWindows[*attempt]()}
	defer r.pacer.close()
	r.finishFrameWait(false)
	if r.pacer.handle == 0 || r.pacer.state != waitRetry || r.pacer.credit {
		t.Fatal("single failure disabled the waitable swap chain")
	}
	if !r.readyToPresent() || !r.pacer.paced() {
		t.Fatal("successful wait did not restore pacing")
	}
	r.finishFrameWait(false)
	if r.pacer.handle == 0 {
		t.Fatal("nonconsecutive failures caused fallback")
	}
	r.finishFrameWait(false)
	if r.pacer.handle != h || r.pacer.state != waitPolling || !r.readyToPresent() || r.pacer.wake != nil || r.pacer.paced() {
		t.Fatal("repeated failures did not restore immediate presentation")
	}
	for i := range 4 {
		_, refresh := r.queue.Push(nil, []byte{0, 0, 1, 0x61, 1}, "H.264", false)
		if refresh != (i == 3) {
			t.Fatal("fallback did not restore the three-frame limit")
		}
	}
	// No submission has started the fallback cadence yet. Probing an
	// unsignalled event must not block or start another DXGI wait.
	for range 4 {
		if !r.readyToPresent() || r.pacer.wake != nil || r.pacer.paced() {
			t.Fatal("fallback blocked on an unavailable signal")
		}
	}
	if err := windows.SetEvent(h); err != nil {
		t.Fatal(err)
	}
	if !r.readyToPresent() || !r.pacer.paced() || r.pacer.credit || r.pacer.wake != nil {
		t.Fatal("failed to resume on the first usable signal")
	}
	if status, err := windows.WaitForSingleObject(h, 0); err != nil || status != uint32(windows.WAIT_TIMEOUT) {
		t.Fatal("presentation did not consume the signal")
	}
	r.queue.Push(nil, []byte{0, 0, 1, 0x65, 1}, "H.264", false)
	for range 11 {
		if _, refresh := r.queue.Push(nil, []byte{0, 0, 1, 0x61, 1}, "H.264", false); refresh {
			t.Fatal("recovery did not restore the burst queue")
		}
	}
}

func TestWinPacingRecoversAfterTwoTimeouts(t *testing.T) {
	h, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := winRenderer{pacer: winPacer{handle: h, pending: true}, queue: decoder.NewWindows[*attempt]()}
	defer r.pacer.close()
	for _, want := range []frameWaitState{waitRetry, waitPolling} {
		if r.readyToPresent() {
			t.Fatal("unsignalled event skipped the bounded wait")
		}
		select {
		case ok := <-r.pacer.wake:
			r.finishFrameWait(ok)
			if ok || r.pacer.state != want {
				t.Fatalf("wait result %t, state %d, want timeout and state %d", ok, r.pacer.state, want)
			}
		case <-time.After(time.Second):
			t.Fatal("bounded wait did not finish")
		}
	}
	if !r.readyToPresent() || r.pacer.wake != nil || r.pacer.paced() {
		t.Fatal("started a third wait while the signal was unavailable")
	}
	if err := windows.SetEvent(h); err != nil {
		t.Fatal(err)
	}
	if !r.readyToPresent() || !r.pacer.paced() {
		t.Fatal("did not resume after two actual timeouts")
	}
}

func TestWinPacingFallbackCoalescesUntilSignalOrDeadline(t *testing.T) {
	h, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := winRenderer{pacer: winPacer{handle: h, state: waitPolling, pending: true}, queue: decoder.NewWindows[*attempt]()}
	p := &r.pacer
	defer p.close()
	p.nextFallback = time.Now().Add(time.Second / 60)
	if r.readyToPresent() || p.fallbackWake == nil || p.wake != nil {
		t.Fatal("expected a deadline without a blocking DXGI wait")
	}
	select {
	case <-p.fallbackWake:
		p.fallbackWake = nil
		if !r.readyToPresent() || p.paced() {
			t.Fatal("last picture could not be submitted at the fallback deadline")
		}
	case <-time.After(time.Second):
		t.Fatal("no wake for a final static picture")
	}

	p.nextFallback = time.Now().Add(time.Hour)
	if r.readyToPresent() || p.fallbackWake == nil {
		t.Fatal("missing fallback timer")
	}
	wake := p.fallbackWake
	for range 8 {
		if r.readyToPresent() || p.fallbackWake != wake {
			t.Fatal("newer picture postponed the existing deadline")
		}
	}
	if err := windows.SetEvent(h); err != nil {
		t.Fatal(err)
	}
	if !r.readyToPresent() || !p.paced() || p.fallbackWake != nil || !p.nextFallback.IsZero() || p.credit {
		t.Fatal("real signal did not supersede the fallback deadline")
	}
}

func TestWinPacingUsesCompletedWaitDuringDecodeBurst(t *testing.T) {
	for _, ok := range []bool{true, false} {
		wake := make(chan bool, 1)
		r := winRenderer{pacer: winPacer{handle: 1, wake: wake, pending: true}}
		if r.readyToPresent() || r.pacer.wake != wake {
			t.Fatal("decoder did not leave the outstanding wait alone")
		}
		wake <- ok
		if !r.readyToPresent() || r.pacer.wake != nil || len(wake) != 0 || r.pacer.credit || r.pacer.paced() != ok {
			t.Fatal("latest picture did not use the completed wait exactly once")
		}
	}
}

func TestWinPacingSkipsInvalidatedImage(t *testing.T) {
	for _, failed := range []bool{true, false} {
		// The decoder failed, or resize left no drawable texture.
		r := winRenderer{mftOutputFailed: failed, pacer: winPacer{handle: 1, pending: true}}
		r.finishFrameWait(true)
		r.flushPresentation()
		if r.pacer.pending || r.presentedCount != 0 || !r.pacer.credit {
			t.Fatal("invalid image consumed a presentation slot")
		}
	}
}

func TestWinPacingKeepsCreditAcrossDecoderReset(t *testing.T) {
	r := winRenderer{pacer: winPacer{handle: 1, wake: make(chan bool, 1), pending: true}}
	p := &r.pacer
	if r.readyToPresent() {
		t.Fatal("consumed another credit during an outstanding wait")
	}
	// A route or format change invalidates the image before the wait finishes.
	p.pending = false
	r.finishFrameWait(true)
	p.pending = true
	if !r.readyToPresent() || p.credit {
		t.Fatal("lost or reused a signalled frame credit")
	}
	r.finishFrameWait(true)
	if p.credit {
		t.Fatal("credited an image that was ready for immediate submission")
	}
}
