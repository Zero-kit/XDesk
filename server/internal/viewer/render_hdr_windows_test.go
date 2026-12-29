//go:build windows

package viewer

import (
	"runtime"
	"testing"
	"unsafe"

	"xdesk/server/internal/viewer/decoder"
	"xdesk/server/internal/wincom"
)

// The software D3D11 device lets Windows CI compile and execute the same
// shader without a physical HDR monitor. Model the two P010 SRVs separately
// so this test doesn't depend on DXVA or a vendor's video driver.
func TestWinHDR10PixelShader(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const w, h = 12, 2
	r := &winRenderer{swapW: w, swapH: h, visW: w, visH: h}
	defer r.releaseAll()
	hr, _, _ := procD3D11CreateDevice.Call(0, 5, 0, 0, 0, 0, 7, // D3D_DRIVER_TYPE_WARP
		uintptr(unsafe.Pointer(&r.dev)), 0, uintptr(unsafe.Pointer(&r.dc)))
	if err := wincom.CheckHR("D3D11CreateDevice(WARP)", hr); err != nil {
		t.Fatal(err)
	}
	if err := r.initShaders(); err != nil {
		t.Fatal(err)
	}
	blob, err := compileHLSL("PSMainP010", "ps_5_0")
	if err != nil {
		t.Fatal(err)
	}
	defer blob.Release()
	r.psP010, err = r.dev.GetObject("CreatePixelShader(P010)", 15, blob.Call(3), blob.Call(4), 0)
	if err != nil {
		t.Fatal(err)
	}

	texture := func(width, height, format, bind uint32) *wincom.Object {
		d := d3d11Texture2DDesc{Width: width, Height: height, MipLevels: 1, ArraySize: 1, Format: format, SampleCount: 1, BindFlags: bind}
		if bind == 0 {
			d.Usage, d.CPUAccessFlags = 3, 0x20000 // STAGING, READ
		}
		tex, err := r.dev.GetObject("CreateTexture2D", 5, unsafe.Pointer(&d), 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(tex.Release)
		return tex
	}
	plane := func(tex *wincom.Object, codes []uint16) *wincom.Object {
		for i := range codes {
			codes[i] <<= 6
		}
		r.dc.Call(48, tex, 0, 0, unsafe.Pointer(&codes[0]), w*2, 0)
		srv, err := r.dev.GetObject("CreateShaderResourceView", 7, tex, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(srv.Release)
		return srv
	}
	// Black, 50% PQ, white and the BT.2020 primaries, two pixels per chroma sample.
	row := []uint16{64, 64, 502, 502, 940, 940, 294, 294, 658, 658, 116, 116}
	y := plane(texture(w, h, 56, 8), append(row, row...))
	uv := plane(texture(w/2, h/2, 35, 8), []uint16{512, 512, 512, 512, 512, 512, 387, 960, 189, 100, 960, 476})
	dst := texture(w, h, 24, 0x20)
	r.rtv, err = r.dev.GetObject("CreateRenderTargetView", 9, dst, 0)
	if err != nil {
		t.Fatal(err)
	}
	r.drawVideoTexture(y, uv, w, h, false, true)
	r.dc.Call(33, 0, 0, 0)
	readback := texture(w, h, 24, 0)
	r.dc.Call(47, readback, dst) // CopyResource
	var mapped struct {
		data                 *uint32
		rowPitch, depthPitch uint32
	}
	if err := r.dc.Invoke("Map", 14, readback, 0, 1, 0, unsafe.Pointer(&mapped)); err != nil {
		t.Fatal(err)
	}
	defer r.dc.Call(15, readback, 0)
	want := [6][3]int{{0, 0, 0}, {512, 512, 512}, {1023, 1023, 1023}, {1023, 0, 0}, {0, 1023, 0}, {0, 0, 1023}}
	for x, pixel := range unsafe.Slice(mapped.data, w) {
		for i, code := range want[x/2] {
			got := int(pixel >> (10 * i) & 1023)
			if got < code-1 || got > code+1 {
				t.Fatalf("pixel %d channel %d: got %d want %d", x, i, got, code)
			}
		}
	}
}

func TestWinHDR10MonitorRecheckAfterDelayedFrame(t *testing.T) {
	r := &winRenderer{mft: new(decoder.Transform), mftHDR10: true}
	r.swapPQ = true
	if !r.applyPendingResize() || !r.applyPendingResize() {
		t.Fatal("monitor recheck lost while waiting for decoder output")
	}
	r.mft = nil
	if r.applyPendingResize() || r.drawNV12() {
		t.Fatal("attempted to present a retired HDR surface")
	}
}
