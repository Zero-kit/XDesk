// Package capture runs platform encoders. Its inputs describe one generation,
// independent of the peer, signaling and transport lifetimes.
package capture

import (
	"context"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
)

// State belongs to one capture generation. A late callback from a stopped
// encoder must never overwrite the settings of another capture or peer.
type State struct {
	CanSendCAD         bool   `json:"can_send_cad"`
	ErrorCode          string `json:"error_code,omitempty"`
	Error              string `json:"error,omitempty"`
	Type               string `json:"type"`
	OS                 string `json:"os,omitempty"`
	Quality            string `json:"quality,omitempty"`
	FPS                int    `json:"fps_cap,omitempty"`
	Bitrate            int    `json:"bitrate_kbps,omitempty"`
	TargetKbps         int    `json:"target_kbps,omitempty"`
	EncoderKbps        int    `json:"encoder_kbps,omitempty"`
	Pipeline           string `json:"pipeline,omitempty"`
	Rotation           int    `json:"degrees"`
	HDR10              bool   `json:"hdr10"`
	AV1Fallback        bool   `json:"av1_fallback,omitempty"`
	Chroma444          bool   `json:"chroma_444"`
	RequestedChroma444 bool   `json:"requested_chroma_444"`
	CursorUnavailable  bool   `json:"remote_cursor_unavailable,omitempty"`
	CursorOverlay      bool   `json:"cursor_overlay"`
	CursorIncluded     bool   `json:"-"`
	EncodedCodec       string `json:"-"`
}

const BackgroundFPS = 1

func FPS(requested, hz int) int {
	if requested <= 0 {
		if hz <= 1 {
			return 60
		}
		return min(hz, 120)
	}
	if hz > 1 {
		return min(requested, hz)
	}
	return requested
}

func NativeWindows(encoder string) bool {
	return encoder == "native" || os.Getenv("XDESK_NATIVE_ONLY") == "1" || os.Getenv("XDESK_DISABLE_FFMPEG_HW") == "1"
}

func SendLatestBitrate(ch chan int, kbps int) {
	if ch == nil || kbps <= 0 {
		return
	}
	select {
	case ch <- kbps:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- kbps:
		default:
		}
	}
}

type firstFrameKey struct{}

func frameLatch(ctx context.Context) *atomic.Bool {
	f, _ := ctx.Value(firstFrameKey{}).(*atomic.Bool)
	return f
}

func IsWayland() bool {
	return runtime.GOOS == "linux" && (os.Getenv("WAYLAND_DISPLAY") != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland"))
}

func SetActiveVideo(w CodecAwareSampleWriter, hevc, hdr10 bool) {
	if wire, ok := w.(interface{ SetVideoFormat(string, bool) }); ok {
		wire.SetVideoFormat(AnnexBCodec(hevc), hdr10)
	} else {
		w.SetActiveCodec(hevc)
	}
}

func AnnexBCodec(hevc bool) string {
	if hevc {
		return HEVC
	}
	return H264
}

// A negotiated RTP stream cannot change its codec without renegotiation.
type fixedCodecWriter interface{ IsLockedHEVC() bool }

func WithOptions(ctx context.Context, options Options) context.Context {
	return context.WithValue(ctx, captureControlKey{}, options)
}
func WithObserver(ctx context.Context, fn func(State)) context.Context {
	return context.WithValue(ctx, captureCallbackKey{}, fn)
}
func WithMeter(ctx context.Context, meter *Counters) context.Context {
	return context.WithValue(ctx, captureCounterKey{}, meter)
}
func WithFirstFrame(ctx context.Context, first *atomic.Bool) context.Context {
	return context.WithValue(ctx, firstFrameKey{}, first)
}
func WithPool(ctx context.Context, pool *Pool) context.Context {
	return context.WithValue(ctx, poolKey{}, pool)
}
