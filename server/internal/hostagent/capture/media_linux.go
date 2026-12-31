//go:build linux && !android && cgo

package capture

/*
#cgo CFLAGS: -I${SRCDIR}/../../../media/xdesk_media
#cgo LDFLAGS: -ldl
#include "media_loader_linux.h"
#define XDESK_LIBYUV_HOST
#include "../../mediaconvert/libyuv_linux.h"

// 24-bit TrueColor in little-endian 32-bit pixels, limited range BT.709.
// The caller checks even dimensions, byte count and RGB masks.
static void bgrx_nv12(const uint8_t *src, uint8_t *out, int w, int h) {
    uint8_t *uv = out + w*h;
    const XDeskLibyuv *yuv = xdesk_libyuv_api();
    // libyuv's ARGB is B,G,R,A in little-endian bytes; alpha is ignored here.
    if (yuv->argb_to_nv12 && yuv->argb_to_nv12(src, w*4, out, w, uv, w, yuv->argb_bt709, w, h) == 0) {
        return;
    }
    for (int y = 0; y < h; y += 2) {
        for (int x = 0; x < w; x += 2) {
            int r = 0, g = 0, b = 0;
            for (int j = 0; j < 2; ++j) {
                for (int i = 0; i < 2; ++i) {
                    int k = (y+j)*w + x+i;
                    const uint8_t *p = src + k*4;
                    b += p[0]; g += p[1]; r += p[2];
                    out[k] = 16 + ((47*p[2] + 157*p[1] + 16*p[0] + 128) >> 8);
                }
            }
            *uv++ = (131584 - 26*r - 86*g + 112*b) >> 10;
            *uv++ = (131584 + 112*r - 102*g - 10*b) >> 10;
        }
    }
}
*/
import "C"

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func supportsBGRX(setup *xproto.SetupInfo, screen *xproto.ScreenInfo) bool {
	if setup.ImageByteOrder != xproto.ImageOrderLSBFirst || screen.RootDepth != 24 {
		return false
	}
	for _, format := range setup.PixmapFormats {
		if format.Depth != 24 || format.BitsPerPixel != 32 {
			continue
		}
		for _, d := range screen.AllowedDepths {
			for _, v := range d.Visuals {
				if v.VisualId == screen.RootVisual {
					return v.Class == xproto.VisualClassTrueColor && v.RedMask == 0xff0000 && v.GreenMask == 0xff00 && v.BlueMask == 0xff
				}
			}
		}
	}
	return false
}

func mediaLibraryPath() string {
	path := os.Getenv("XDESK_MEDIA_LIBRARY")
	if path == "" {
		exe, err := os.Executable()
		if err != nil {
			return ""
		}
		path = filepath.Join(filepath.Dir(exe), "libxdesk_media.so")
	}
	if !filepath.IsAbs(path) {
		return ""
	}
	return path
}

// Optional in-process X11 path. Decline modes that cannot be reproduced here.
// A consumed stream returns true on cancellation or transport write failure.
func TryMediaX11(ctx context.Context, track SampleWriter, fps, rate int) bool {
	ctrl := OptionsFrom(ctx)
	if os.Getenv("XDESK_MEDIA_X11") != "1" || IsWayland() || os.Getenv("DISPLAY") == "" ||
		ctrl.Chroma444 || ctrl.HDR10 || ctrl.RemoteCursor || fps < 1 || fps > 144 {
		return false
	}
	conn, err := xgb.NewConn()
	if err != nil {
		return false
	}
	defer conn.Close()
	setup := xproto.Setup(conn)
	screen := setup.DefaultScreen(conn)
	w, h := int(screen.WidthInPixels), int(screen.HeightInPixels)
	if !supportsBGRX(setup, screen) || w <= 0 || h <= 0 || w > 8192 || h > 8192 || w%2 != 0 || h%2 != 0 {
		return false
	}
	rate = ctrl.OpenBitrate(rate)
	cfg := C.XDeskEncConfig{width: C.int32_t(w), height: C.int32_t(h), fps: C.int32_t(fps), bitrate_kbps: C.int32_t(rate), gop_frames: C.int32_t(fps * 2), codec: C.XDESK_CODEC_H264, prefer_backend: C.XDESK_BACKEND_AUTO}
	codec := H264
	if ctrl.AV1 {
		cfg.codec, codec = C.XDESK_CODEC_AV1, AV1
	} else if cw, ok := track.(CodecAwareSampleWriter); ok && cw.PreferHEVC() {
		cfg.codec, codec = C.XDESK_CODEC_HEVC, HEVC
	}
	path := mediaLibraryPath()
	if path == "" {
		return false
	}
	lib := C.CString(path)
	defer C.free(unsafe.Pointer(lib))
	enc := C.media_open(lib, &cfg)
	// A relay can accept AVC when the preferred HEVC encoder is absent.
	// Fixed WebRTC payloads must keep their negotiated codec.
	if _, locked := track.(fixedCodecWriter); enc == nil && codec == HEVC && !locked {
		cfg.codec, codec = C.XDESK_CODEC_H264, H264
		enc = C.media_open(lib, &cfg)
	}
	if enc == nil {
		return false
	}
	defer C.media_close(enc)
	src := x11Media{
		frames: x11Frames{conn: conn, root: xproto.Drawable(screen.Root), w: uint16(w), h: uint16(h)},
		w:      w, h: h, frame: make([]byte, w*h*3/2), enc: enc,
	}
	src.frames.open()
	defer src.frames.close()
	log.Printf("[capture] X11 MIT-SHM attached=%t libyuv NV12 available=%t", src.frames.pixels != nil, C.xdesk_libyuv_api().argb_to_nv12 != nil)
	if err := runMediaSession(ctx, track, &src, codec, fps, 0, &rate); err != nil {
		log.Printf("[capture] X11 media fallback: %v", err)
		return false
	}
	return true
}

type x11Media struct {
	frames x11Frames
	w, h   int
	frame  []byte
	enc    *C.MediaLibrary
}

func (s *x11Media) pipeline() string {
	var caps C.XDeskEncCaps
	if C.media_caps(s.enc, &caps) != C.XDESK_OK {
		return ""
	}
	return "X11 + xdesk_media (" + C.GoString(&caps.encoder.name[0]) + ")"
}

func (s *x11Media) retune(kbps int) bool {
	return C.media_retune(s.enc, C.int(kbps)) == C.XDESK_OK
}

func (s *x11Media) encode(pts int64, force bool) ([]byte, error) {
	raw, err := s.frames.read()
	if err != nil {
		return nil, err
	}
	ptr := func(buf []byte) *C.uint8_t { return (*C.uint8_t)(unsafe.Pointer(&buf[0])) }
	C.bgrx_nv12(ptr(raw), ptr(s.frame), C.int(s.w), C.int(s.h))
	var pkt C.XDeskEncodedPacket
	var key C.int
	if force {
		key = 1
	}
	rc := C.media_encode(s.enc, ptr(s.frame), C.int(s.w), C.int(s.h), C.int64_t(pts), key, &pkt)
	if rc == C.XDESK_ERR_AGAIN {
		return nil, nil
	}
	if rc != C.XDESK_OK || pkt.data == nil || pkt.size == 0 || pkt.size > 64<<20 {
		return nil, fmt.Errorf("invalid media output: %d", rc)
	}
	return C.GoBytes(unsafe.Pointer(pkt.data), C.int(pkt.size)), nil
}
