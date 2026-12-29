//go:build windows || (linux && cgo && !android)

package capture

import (
	"context"
	"errors"
	"fmt"
	"time"

	"xdesk/server/internal/stream"

	"github.com/pion/webrtc/v4/pkg/media"
)

// Platform adapters own their buffers. A successful encode transfers a Go
// copy of exactly one access unit. An empty packet means no output yet.
type mediaSource interface {
	encode(pts int64, force bool) ([]byte, error)
	retune(int) bool
	pipeline() string
}

// A nil result means the transport is finished. Only capture/codec errors
// should cause the platform to try another capture route.
func runMediaSession(ctx context.Context, track SampleWriter, src mediaSource, codec string, fps, rotation int, rate *int) error {
	ctrl := OptionsFrom(ctx)
	period := time.Second / time.Duration(fps)
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	rates, refresh := ctrl.Bitrate, ctrl.Refresh
	var writer *confirmedWriter
	var pts int64
	var lastChange time.Time
	lastOutput := time.Now()
	pending := 0
	force := true
	for {
		select {
		case <-ctx.Done():
			return nil
		case target, ok := <-rates:
			if !ok {
				rates = nil
			} else if target > 0 {
				pending = target
			}
			continue
		case _, ok := <-refresh:
			if !ok {
				refresh = nil
			} else {
				force = true
			}
			continue
		case <-ticker.C:
		}
		if pending > 0 && pending != *rate && time.Since(lastChange) >= time.Second {
			if !src.retune(pending) {
				return fmt.Errorf("media retune to %d kbps failed", pending)
			}
			*rate, pending, lastChange = pending, 0, time.Now()
			writer = nil
			force = true
		}
		data, err := src.encode(pts, force)
		pts++
		if err != nil {
			return err
		}
		if len(data) == 0 {
			if time.Since(lastOutput) > 3*time.Second {
				return errors.New("media encoder stalled")
			}
			continue
		}
		force = false
		now := time.Now()
		if writer == nil {
			if !cliDecoderReady(data, codec) || (ctrl.HDR10 && !stream.HDR10SPS(data)) {
				return errors.New("media stream missing independent first frame or HDR metadata")
			}
			name := src.pipeline()
			if name == "" {
				return errors.New("missing media encoder capabilities")
			}
			if codec == AV1 {
				if cw, ok := track.(interface{ SetActiveCodecName(string) }); ok {
					cw.SetActiveCodecName(codec)
				}
			} else if cw, ok := track.(CodecAwareSampleWriter); ok {
				SetActiveVideo(cw, codec == HEVC, ctrl.HDR10)
			}
			writer = Observe(ctx, track, name, fps, *rate, rotation, codec)
			writer.encodedOutput = captureMeter(ctx)
		}
		if ctx.Err() != nil || writer.WriteSample(media.Sample{Data: data, Duration: now.Sub(lastOutput)}) != nil {
			return nil
		}
		lastOutput = now
	}
}
