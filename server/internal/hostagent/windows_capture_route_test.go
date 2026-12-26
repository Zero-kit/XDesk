package hostagent

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/pion/webrtc/v4/pkg/media"
)

func TestWindowsSDRRoutesAlwaysKeepANativeFallback(t *testing.T) {
	for _, cursor := range []bool{false, true} {
		for _, chroma := range []bool{false, true} {
			request := captureControl{
				display: 3, remoteCursor: cursor, chroma444: chroma,
				refresh: make(chan struct{}, 1), bitrate: make(chan int, 1),
				ceiling: func() int { return 4500 },
			}
			ctx := context.WithValue(t.Context(), captureControlKey{}, request)
			auto, useCLI := windowsSDRRoute(ctx, false)
			if auto != ctx || useCLI != (cursor || chroma) {
				t.Fatalf("wrong automatic route for cursor=%v 444=%v", cursor, chroma)
			}
			// The same route is used when only native was selected and when
			// no FFmpeg candidate could deliver a frame.
			native, useCLI := windowsSDRRoute(auto, true)
			got := controls(native)
			if useCLI || got.remoteCursor || got.chroma444 || got.display != 3 ||
				got.refresh != request.refresh || got.bitrate != request.bitrate || got.openBitrate(8000) != 4500 {
				t.Fatalf("no viable native fallback for cursor=%v 444=%v", cursor, chroma)
			}
			if original := controls(ctx); original.chroma444 != chroma || original.remoteCursor != cursor {
				t.Fatal("mutated the request used by stream.state")
			}
		}
	}
}

func TestWindowsNativeFallbackConfirmsFirstFrameOnOriginalRoute(t *testing.T) {
	for _, codec := range []string{codecH264, codecHEVC} {
		var first atomic.Bool
		var state captureState
		request := captureControl{remoteCursor: true, chroma444: codec == codecH264}
		parent := context.WithValue(t.Context(), captureControlKey{}, request)
		parent = context.WithValue(parent, firstFrameKey{}, &first)
		parent = context.WithValue(parent, captureCallbackKey{}, func(s captureState) { state = s })
		ctx, useCLI := windowsSDRRoute(parent, true)
		if useCLI {
			t.Fatal("native-only capture attempted FFmpeg")
		}
		sink := &recordingSampleWriter{}
		writer := observeCapture(ctx, sink, "MFT", 60, 5000, 0, codec)
		if first.Load() || state.Pipeline != "" {
			t.Fatal("route was reported before output")
		}
		if err := writer.WriteSample(media.Sample{Data: []byte{1}}); err != nil {
			t.Fatal(err)
		}
		if !first.Load() || len(sink.samples) != 1 || state.Pipeline != "MFT" ||
			state.Chroma444 || state.HDR10 || state.encodedCodec != codec {
			t.Fatalf("unexpected fallback confirmation: %+v", state)
		}
	}
}
