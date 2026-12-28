//go:build windows

package viewer

import (
	"encoding/hex"
	"os"
	"testing"
	"unsafe"

	"xdesk/server/internal/stream"
	"xdesk/server/internal/winvideo"
)

// Single red 320x180 Annex-B pictures. Generated with libx265 bframes=0,
// no-info=1, Main 8-bit BT.709 or Main10 limited-range BT.2020/PQ. No
// external encoder or video capture permission is needed on the test PC.
func testWinHEVCFrame(t *testing.T, hdr10 bool) encodedFrame {
	t.Helper()
	raw := "0000000140010c01ffff01600000030090000003000003003c9280900000000142010101600000030090000003000003003ca00a080b9f7964a924caf016a020202080000003008000001e04000000014401c172b422400000012801af0a60fa36823ff5709f4760344f7cee29c295c11c7d4604e8689420000003000003000003000003000003000003000029a0"
	if hdr10 {
		raw = "0000000140010c01ffff02200000030090000003000003003c9280900000000142010102200000030090000003000003003ca00a080b9f6d964a924caf016a12201208000003000800000301e040000000014401c172b422400000012801af0a60fa36823ff5709f4760344c8b696435c4bc7414a2949800000300000300000300000300000300000300000301cb"
	}
	data, err := hex.DecodeString(raw)
	if err != nil || !stream.DecoderAccessUnitReady(data, true) || stream.HDR10SPS(data) != hdr10 {
		t.Fatal("invalid HEVC test access unit")
	}
	return encodedFrame{data: data, codec: "H.265", hdr10: hdr10}
}

func TestWinHDR10RejectsInvalidStreamAndStaleFailure(t *testing.T) {
	s := NewSession(Config{HDR10: true}, Callbacks{})
	r := &winRenderer{sess: s, mftOwner: newAttempt(), mftHDR10: true}
	r.recoverDecoder("H.265")
	if s.hdr10Rejected.Load() {
		t.Fatal("old decoder disabled HDR on the new route")
	}
	bad := testWinHEVCFrame(t, false)
	bad.owner, bad.hdr10 = s.attempt.Load(), true
	r.handleFrame(bad)
	if !s.hdr10Rejected.Load() || s.preferH264.Load() || !r.awaitingIDR {
		t.Fatal("an SDR access unit labelled HDR10 must request HEVC SDR")
	}
	if err := r.initMFT("H.265", false, true, 320, 180); err == nil {
		t.Fatal("accepted HDR10 without a D3D11 device manager")
	}
}

// Run on an HDR-enabled Windows monitor with a Main10-capable HEVC MFT.
// Exercise the actual transform, DXVA surfaces and swap chain in both
// directions without changing the codec, resolution or connection.
func TestWinHDR10DecoderTransitions(t *testing.T) {
	if os.Getenv("XDESK_TEST_WINDOWS_HDR10") != "1" {
		t.Skip("set XDESK_TEST_WINDOWS_HDR10=1 on a Windows HDR desktop")
	}
	r := &winRenderer{hwnd: newWinPopupTestWindow(t), wantW: 320, wantH: 180}
	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if err := checkHR("CoInitializeEx", hr); err != nil {
		t.Fatal(err)
	}
	defer procCoUninitialize.Call()
	hr, _, _ = procMFStartup.Call(0x00020070, 0)
	if err := checkHR("MFStartup", hr); err != nil {
		t.Fatal(err)
	}
	defer procMFShutdown.Call()
	defer r.releaseAll()
	if err := r.initD3D11(); err != nil {
		t.Fatal(err)
	}
	for _, hdr10 := range []bool{false, true, false} {
		frame := testWinHEVCFrame(t, hdr10)
		for range 12 {
			r.handleFrame(frame)
			if r.mft == nil {
				t.Fatalf("failed to decode HEVC (HDR10=%t)", hdr10)
			}
			if r.presentedCount > 0 {
				break
			}
		}
		if r.presentedCount == 0 || r.mftHDR10 != hdr10 || r.swapPQ != hdr10 {
			t.Fatalf("HDR10=%t, presented=%d, decoder HDR=%t, swap chain PQ=%t", hdr10, r.presentedCount, r.mftHDR10, r.swapPQ)
		}
		if hdr10 && (r.nv12Tex == nil || r.useSW || r.useAYUV) {
			t.Fatal("HDR10 requires GPU planar output")
		}
		if !r.useSW && !r.useAYUV {
			var desc d3d11Texture2DDesc
			r.nv12Tex.call(10, unsafe.Pointer(&desc))
			if hdr10 != (desc.Format == winvideo.FormatP010) {
				t.Fatalf("HDR10=%t, unexpected DXGI texture format %d", hdr10, desc.Format)
			}
		}
	}
}
