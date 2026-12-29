package hostagent

import (
	"context"
	"log"
	"os/exec"
	"sync"
	"sync/atomic"

	"xdesk/server/internal/displayprotocol"
	"xdesk/server/internal/hostagent/encode"
	"xdesk/server/internal/product"
	"xdesk/server/internal/stream"

	"github.com/pion/webrtc/v4/pkg/media"
)

type captureCallbackKey struct{}

func notifyCapture(ctx context.Context, state captureState) {
	if fn, ok := ctx.Value(captureCallbackKey{}).(func(captureState)); ok && ctx.Err() == nil {
		fn(state)
	}
}

// A successful enqueue is not a successful write. Carry the generation's
// latch with the encoded sample up to the actual transport write.
type trackedVideoWriter interface {
	writeTracked(media.Sample, *atomic.Bool) error
}

func writeCapture(w SampleWriter, s media.Sample, first *atomic.Bool) error {
	if first != nil && !first.Load() {
		if track, ok := w.(trackedVideoWriter); ok {
			return track.writeTracked(s, first)
		}
		err := w.WriteSample(s)
		if err == nil && len(s.Data) > 0 {
			first.Store(true)
		}
		return err
	}
	return w.WriteSample(s)
}

type confirmedWriter struct {
	latch *atomic.Bool
	SampleWriter
	first   sync.Once
	confirm func([]byte)
	observe func([]byte)
}

func (w *confirmedWriter) WriteSample(sample media.Sample) error {
	err := writeCapture(w.SampleWriter, sample, w.latch)
	if err == nil && len(sample.Data) > 0 {
		w.first.Do(func() { w.confirm(sample.Data) })
		if w.observe != nil {
			w.observe(sample.Data)
		}
	}
	return err
}

func observeCapture(ctx context.Context, track SampleWriter, pipeline string, fps, bitrate, rotation int, codec string) *confirmedWriter {
	return &confirmedWriter{SampleWriter: track, latch: frameLatch(ctx), confirm: func(data []byte) {
		ctrl := controls(ctx)
		state := captureState{Pipeline: pipeline, FPS: fps, Bitrate: bitrate, Rotation: rotation, HDR10: ctrl.hdr10, encodedCodec: codec, cursorIncluded: ctrl.remoteCursor}
		state.Chroma444 = ctrl.chroma444 && stream.Chroma444SPS(data, codec)
		notifyCapture(ctx, state)
	}}
}

func observeCLICapture(ctx context.Context, track SampleWriter, pipeline string, fps, bitrate, rotation int, codec string) SampleWriter {
	w := observeCapture(ctx, track, pipeline, fps, bitrate, rotation, codec)
	if frames, ok := ctx.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver); ok {
		w.observe = func(data []byte) {
			if ctx.Err() == nil {
				frames.observe(cliDecoderReady(data, codec))
			}
		}
		if frames.output != nil {
			return &cliOutput{ctx: ctx, frames: frames, codec: codec, track: w}
		}
	}
	return w
}

// SampleWriter abstracts WebRTC track writes and WebSocket relay frame writes.
type SampleWriter interface {
	WriteSample(s media.Sample) error
}

// CodecAwareSampleWriter is implemented by transports (e.g. QUIC) that can switch between H.264 and H.265 dynamically.
type CodecAwareSampleWriter interface {
	SampleWriter
	PreferHEVC() bool
	SetActiveCodec(isHEVC bool)
}

type DisplayMode = displayprotocol.Mode

// DisplayInfo is the host's topology entry. Removal capability is calculated
// for the receiving session before publishing an inventory.
type DisplayInfo struct {
	Modes       []DisplayMode
	NameEN      string
	ID          uint32
	Name        string
	Width       int
	Height      int
	RefreshRate int
	IsMain      bool
	IsVirtual   bool
	Managed     bool
	automatic   bool
}

func wireDisplays(inventory []DisplayInfo) []displayprotocol.Display {
	displays := make([]displayprotocol.Display, 0, len(inventory))
	for _, d := range inventory {
		displays = append(displays, displayprotocol.Display{
			ID: d.ID, Name: d.Name, NameEN: d.NameEN, Width: d.Width, Height: d.Height,
			RefreshRate: d.RefreshRate, IsMain: d.IsMain, IsVirtual: d.IsVirtual,
			Managed: d.Managed, Modes: d.Modes,
		})
	}
	return displays
}

// startFFmpegCapture serves as fallback when native OS capture/encoder is unavailable (e.g. Linux X11 or headless VMs).
func startFFmpegCapture(ctx context.Context, track SampleWriter, fps int, bitrateKbps int) {
	if fps <= 0 {
		fps = 60
	}
	if bitrateKbps <= 0 {
		bitrateKbps = product.CaptureBitrateKbps
	}

	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		log.Printf("[capture] ffmpeg fallback unavailable; streaming DataChannel-only")
		return
	}

	args := encode.FFmpegArgs(fps, bitrateKbps, controls(ctx).remoteCursor)
	track = observeCLICapture(ctx, track, "FFmpeg", fps, bitrateKbps, 0, codecH264)
	if err := streamFFmpegH264(ctx, ffmpegPath, args, track, fps); err != nil && ctx.Err() == nil {
		log.Printf("[capture] ffmpeg fallback: %v", err)
	}
}
