//go:build linux && !android && cgo && xdesk_media

package hostagent

/*
#cgo CFLAGS: -I${SRCDIR}/../../media/xdesk_media
#cgo LDFLAGS: -lxdesk_media
#include "xdesk_media.h"

// 24-bit TrueColor in little-endian 32-bit pixels, limited range BT.709.
// The caller checks even dimensions, byte count and RGB masks.
static void bgrx_nv12(const uint8_t *src, uint8_t *out, int w, int h) {
    uint8_t *uv = out + w*h;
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
	"log"
	"os"
	"time"
	"unsafe"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/pion/webrtc/v4/pkg/media"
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

// Optional in-process X11 path. Decline modes that cannot be reproduced here.
// A consumed stream returns true on cancellation or transport write failure.
func tryMediaX11(ctx context.Context, track SampleWriter, fps, rate int) bool {
	ctrl := controls(ctx)
	if os.Getenv("XDESK_MEDIA_X11") != "1" || isLinuxWayland() || os.Getenv("DISPLAY") == "" ||
		ctrl.av1 || ctrl.chroma444 || ctrl.hdr10 || ctrl.remoteCursor || fps < 1 || fps > 144 {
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
	rate = ctrl.openBitrate(rate)
	cfg := C.XDeskEncConfig{width: C.int32_t(w), height: C.int32_t(h), fps: C.int32_t(fps), bitrate_kbps: C.int32_t(rate), gop_frames: C.int32_t(fps * 2), codec: C.XDESK_CODEC_H264, prefer_backend: C.XDESK_BACKEND_AUTO}
	enc := C.xdesk_enc_open(&cfg)
	if enc == nil {
		return false
	}
	defer C.xdesk_enc_close(enc)

	if cw, ok := track.(interface{ SetActiveCodecName(string) }); ok {
		cw.SetActiveCodecName(codecH264)
	}
	var writer SampleWriter
	frame := make([]byte, w*h*3/2)
	ptr := func(buf []byte) *C.uint8_t { return (*C.uint8_t)(unsafe.Pointer(&buf[0])) }
	period := time.Second / time.Duration(fps)
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	rates, refresh := ctrl.bitrate, ctrl.refresh
	var pts int64
	var lastChange time.Time
	lastOutput := time.Now()
	pending := 0
	for {
		select {
		case <-ctx.Done():
			return true
		case kbps, ok := <-rates:
			if !ok {
				rates = nil
			} else {
				pending = kbps
			}
			continue
		case _, ok := <-refresh:
			if !ok {
				refresh = nil
			} else {
				C.xdesk_enc_request_keyframe(enc)
			}
			continue
		case <-ticker.C:
		}
		if pending > 0 && pending != rate && time.Since(lastChange) >= time.Second {
			if C.xdesk_enc_set_bitrate(enc, C.int32_t(pending)) != C.XDESK_OK {
				log.Print("[capture] media rate change failed; falling back")
				return false
			}
			rate, pending, lastChange = pending, 0, time.Now()
			writer = nil
		}
		raw, err := xproto.GetImage(conn, xproto.ImageFormatZPixmap, xproto.Drawable(screen.Root), 0, 0, uint16(w), uint16(h), 0xffffffff).Reply()
		if err != nil || raw == nil || len(raw.Data) != w*h*4 {
			return false
		}
		C.bgrx_nv12(ptr(raw.Data), ptr(frame), cfg.width, cfg.height)
		var pkt C.XDeskEncodedPacket
		rc := C.xdesk_enc_encode_nv12(enc, ptr(frame), cfg.width, ptr(frame[w*h:]), cfg.width, C.int64_t(pts), &pkt)
		pts++
		if rc == C.XDESK_ERR_AGAIN && time.Since(lastOutput) < 2*time.Second {
			continue
		}
		if rc != C.XDESK_OK || pkt.size == 0 || pkt.size > 64<<20 {
			return false
		}
		now := time.Now()
		duration := now.Sub(lastOutput)
		lastOutput = now
		if writer == nil {
			var caps C.XDeskEncCaps
			if C.xdesk_enc_get_caps(enc, &caps) != C.XDESK_OK {
				return false
			}
			pipeline := "X11 + xdesk_media (" + C.GoString(&caps.encoder.name[0]) + ")"
			writer = observeCapture(ctx, track, pipeline, fps, rate, 0, codecH264)
		}
		data := C.GoBytes(unsafe.Pointer(pkt.data), C.int(pkt.size))
		if ctx.Err() != nil || writer.WriteSample(media.Sample{Data: data, Duration: duration}) != nil {
			return true
		}
	}
}
