package capture

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/hostagent/capturetest"
)

// A small real-time source isolates the process handover from GPU speed.
// Decode across the boundary with a single FFmpeg decoder. A missing keyframe,
// leaked old frame or concatenated IVF header must not be hidden by a restart.
func TestAV1CLIRetune120(t *testing.T) {
	bin := os.Getenv("XDESK_TEST_FFMPEG")
	if bin == "" {
		t.Skip("set XDESK_TEST_FFMPEG for a real AV1 process handover")
	}
	for _, warm := range []bool{false, true} {
		t.Run(fmt.Sprintf("warm=%t", warm), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			var ceiling atomic.Int32
			ceiling.Store(3000)
			rates := make(chan int, 1)
			ctx = context.WithValue(ctx, captureControlKey{}, Options{
				AV1: true, AutoAV1: true, Bitrate: rates, Ceiling: func() int { return int(ceiling.Load()) },
			})
			out := &retuneAV1Sink{cancel: cancel, request: func() {
				ceiling.Store(1500)
				rates <- 1500
			}}
			ctx = context.WithValue(ctx, captureCallbackKey{}, func(s State) {
				if s.Bitrate == 1500 {
					out.cut = out.count
					out.gap = out.interval
				}
			})
			var policy *cliWarmPolicy
			if warm {
				policy = &cliWarmPolicy{}
			}
			err := refreshableCLI(ctx, 3000, policy, func(child context.Context, kbps int) error {
				src := "black"
				if kbps == 1500 {
					if warm != (child.Value(ffmpegRefreshKey{}).(*ffmpegFrameObserver).ready != nil) {
						return errors.New("unexpected handover path")
					}
					src = "white"
				}
				args := []string{"-nostdin", "-loglevel", "error", "-re", "-f", "lavfi", "-i",
					"color=c=" + src + ":size=128x72:rate=120", "-threads", "1", "-c:v", "libaom-av1",
					"-cpu-used", "8", "-usage", "realtime", "-lag-in-frames", "0", "-b:v", fmt.Sprintf("%dk", kbps),
					"-flush_packets", "1", "-f", "ivf", "pipe:1"}
				reader := newAV1IVFReader(child)
				writer := ObserveCLI(child, out, "FFmpeg", 120, kbps, 0, AV1)
				return StreamVideoProcess(child, bin, args, func(r *bufio.Reader) ([]byte, error) {
					return reader.read(r)
				}, writer, 120)
			})
			if !errors.Is(err, context.Canceled) || out.cut < 86 || out.count < out.cut+10 {
				t.Fatalf("frames=%d, cut=%d, err=%v", out.count, out.cut, err)
			}
			frames := capturetest.SyntheticVideo(t, out.data.Bytes(), "-xerror", "-f", "obu", "-i", "pipe:0",
				"-threads", "1", "-pix_fmt", "yuv420p", "-f", "rawvideo", "pipe:1")
			const size = 128 * 72 * 3 / 2
			if len(frames) != out.count*size {
				t.Fatalf("decoded %d of %d frames", len(frames)/size, out.count)
			}
			for n := 1; n <= out.count; n++ {
				if (frames[(n-1)*size] > 128) != (n >= out.cut) {
					t.Fatalf("stale or corrupt frame %d across boundary %d", n, out.cut)
				}
			}
			t.Logf("AV1 120 FPS, 3000 -> 1500 kbps, %d decoded frames, interval across cut %s", out.count, out.gap)
		})
	}
}

type retuneAV1Sink struct {
	data            bytes.Buffer
	count, cut      int
	last            time.Time
	interval, gap   time.Duration
	request, cancel func()
}

func (s *retuneAV1Sink) WriteSample(sample media.Sample) error {
	now := time.Now()
	s.interval, s.last = now.Sub(s.last), now
	s.data.Write(sample.Data)
	s.count++
	if s.count == 85 {
		s.request()
	}
	if s.cut > 0 && s.count >= s.cut+10 {
		s.cancel()
	}
	return nil
}
