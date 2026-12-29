package capture

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/pion/webrtc/v4/pkg/media"
)

func TestWindowsSDRRoutesAlwaysKeepANativeFallback(t *testing.T) {
	for _, cursor := range []bool{false, true} {
		for _, chroma := range []bool{false, true} {
			request := Options{
				Display: 3, RemoteCursor: cursor, Chroma444: chroma,
				Refresh: make(chan struct{}, 1), Bitrate: make(chan int, 1),
				Ceiling: func() int { return 4500 },
			}
			ctx := context.WithValue(t.Context(), captureControlKey{}, request)
			auto, useCLI := windowsSDRRoute(ctx, false)
			if auto != ctx || useCLI != (cursor || chroma) {
				t.Fatalf("wrong automatic route for cursor=%v 444=%v", cursor, chroma)
			}
			// The same route is used when only native was selected and when
			// no FFmpeg candidate could deliver a frame.
			native, useCLI := windowsSDRRoute(auto, true)
			got := OptionsFrom(native)
			if useCLI || got.RemoteCursor || got.Chroma444 || got.Display != 3 ||
				got.Refresh != request.Refresh || got.Bitrate != request.Bitrate || got.OpenBitrate(8000) != 4500 {
				t.Fatalf("no viable native fallback for cursor=%v 444=%v", cursor, chroma)
			}
			if original := OptionsFrom(ctx); original.Chroma444 != chroma || original.RemoteCursor != cursor {
				t.Fatal("mutated the request used by stream.state")
			}
		}
	}
}

func TestWindowsNativeFallbackConfirmsFirstFrameOnOriginalRoute(t *testing.T) {
	for _, codec := range []string{H264, HEVC} {
		var first atomic.Bool
		var state State
		request := Options{RemoteCursor: true, Chroma444: codec == H264}
		parent := context.WithValue(t.Context(), captureControlKey{}, request)
		parent = context.WithValue(parent, firstFrameKey{}, &first)
		parent = context.WithValue(parent, captureCallbackKey{}, func(s State) { state = s })
		ctx, useCLI := windowsSDRRoute(parent, true)
		if useCLI {
			t.Fatal("native-only capture attempted FFmpeg")
		}
		sink := &recordingSampleWriter{}
		writer := Observe(ctx, sink, "MFT", 60, 5000, 0, codec)
		if first.Load() || state.Pipeline != "" {
			t.Fatal("route was reported before output")
		}
		if err := writer.WriteSample(media.Sample{Data: []byte{1}}); err != nil {
			t.Fatal(err)
		}
		if !first.Load() || len(sink.samples) != 1 || state.Pipeline != "MFT" ||
			state.Chroma444 || state.HDR10 || state.EncodedCodec != codec {
			t.Fatalf("unexpected fallback confirmation: %+v", state)
		}
	}
}
