//go:build linux

package hostagent

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"testing"

	"github.com/jezek/xgb/xfixes"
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
