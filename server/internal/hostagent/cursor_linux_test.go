//go:build linux

package hostagent

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"os"
	"testing"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
)

func TestXCursorImageAlpha(t *testing.T) {
	reply := &xfixes.GetCursorImageReply{
		Width: 2, Height: 1, Xhot: 1, CursorImage: []uint32{0, 0x00FFFFFF},
	}
	if img := xCursorImage(reply); !img.Empty || img.PNG != "" {
		t.Fatalf("zero-alpha cursor must lock without sending a PNG: %+v", img)
	}
	reply.CursorImage[1] = 0xFF123456
	img := xCursorImage(reply)
	if img.Empty || img.Hash == "" || img.HotX != 1 {
		t.Fatalf("visible cursor: %+v", img)
	}
	raw, err := base64.StdEncoding.DecodeString(img.PNG)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, a := decoded.At(1, 0).RGBA()
	if r != 0x1212 || g != 0x3434 || b != 0x5656 || a != 0xffff {
		t.Fatalf("invalid color conversion %x %x %x %x", r, g, b, a)
	}
	reply.CursorImage = nil
	if img := xCursorImage(reply); img.Empty || img.PNG != "" {
		t.Fatal("missing image data must not cause a lock")
	}
}

func TestNativeWaylandDoesNotSampleXWayland(t *testing.T) {
	var s cursorSampler
	defer s.close()
	for _, pipeline := range []string{"", "PipeWire", "wf-recorder", "kmsgrab+h264_vaapi"} {
		o, ok := s.read(0, pipeline)
		if !ok || !o.CursorShowing || !o.bounds.Empty() || !o.warpTarget.Empty() {
			t.Fatalf("unexpected native Wayland sample for %s: %+v", pipeline, o)
		}
	}
}

func TestX11IdleInputRelease(t *testing.T) {
	display := os.Getenv("XDESK_TEST_X11_DISPLAY")
	if display == "" {
		t.Skip("set XDESK_TEST_X11_DISPLAY to a dedicated Xvfb display")
	}
	t.Setenv("DISPLAY", display)
	conn, err := xgb.NewConnDisplay(display)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	checkButton := func(want bool) {
		t.Helper()
		state, err := xproto.QueryPointer(conn, xproto.Setup(conn).DefaultScreen(conn).Root).Reply()
		if err != nil {
			t.Fatal(err)
		}
		if got := state.Mask&xproto.KeyButMaskButton1 != 0; got != want {
			t.Fatalf("button held = %t, want %t", got, want)
		}
	}
	InjectMouseButton(0, true)
	defer InjectMouseButton(0, false)
	checkButton(true)
	InjectMouseButton(0, false)
	checkButton(false)

	readKeys := func() [32]byte {
		t.Helper()
		state, err := xproto.QueryKeymap(conn).Reply()
		if err != nil {
			t.Fatal(err)
		}
		var keys [32]byte
		copy(keys[:], state.Keys[:])
		return keys
	}
	before := readKeys()
	InjectKey(0x41, true)
	defer InjectKey(0x41, false)
	if readKeys() == before {
		t.Fatal("key press not delivered")
	}
	InjectKey(0x41, false)
	InjectKey(256, true)
	if readKeys() != before {
		t.Fatal("key release not delivered")
	}
}
