package hostagent

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/hostagent/capturepipe"
	"xdesk/server/internal/hostagent/encode"
)

// Keep startup diagnostics bounded even on long-running captures.
type captureLog struct{ text strings.Builder }

const captureFirstFrameTimeout = 5 * time.Second

func (b *captureLog) Write(p []byte) (int, error) {
	b.text.Write(p[:min(len(p), 4096-b.text.Len())])
	return len(p), nil
}

func streamVideoProcess(ctx context.Context, bin string, args []string, read func(*bufio.Reader) ([]byte, error), track SampleWriter, fps int, extraFiles ...*os.File) error {
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(child, bin, args...)
	cmd.ExtraFiles = extraFiles
	var stderr captureLog
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Close our end on cancellation too. A descendant of the encoder may
	// otherwise keep the read blocked after the encoder itself exits.
	stopClose := context.AfterFunc(child, func() { _ = stdout.Close() })
	defer stopClose()
	// Only bound startup. Once the first frame is available, a static
	// desktop may stay quiet indefinitely.
	wait := captureFirstFrameTimeout
	if ctrl := controls(ctx); ctrl.autoAV1 && ctrl.av1 && len(args) >= 2 && args[len(args)-2] == "ivf" {
		wait = encode.AutoAV1StartTimeout
	}
	timeout := time.AfterFunc(wait, cancel)
	r := bufio.NewReaderSize(stdout, 64<<10)
	frame, err := read(r)
	timedOut := !timeout.Stop()
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	for !timedOut && err == nil && child.Err() == nil {
		if err = track.WriteSample(media.Sample{Data: frame, Duration: time.Second / time.Duration(fps)}); err != nil {
			break
		}
		frame, err = read(r)
		if err == io.EOF {
			err = nil
			break
		}
	}
	// A malformed length or writer failure may leave the producer blocked
	// on the pipe. Always reap it, and bound shutdown after stdout closes.
	if timedOut || err != nil {
		cancel()
	}
	shutdown := time.AfterFunc(time.Second, cancel)
	waitErr := cmd.Wait()
	shutdown.Stop()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if timedOut {
		err = fmt.Errorf("capture process timed out before its first frame")
	} else if err == nil {
		err = waitErr
	}
	if msg := strings.TrimSpace(stderr.text.String()); err != nil && msg != "" {
		return fmt.Errorf("%w (%s)", err, msg)
	}
	return err
}

func streamFFmpegH264(ctx context.Context, bin string, args []string, track SampleWriter, fps int) error {
	// FFmpeg 9 removed -vsync. Older distribution builds only support it.
	options := append(args[:len(args):len(args)], "-fps_mode", "vfr", "-flush_packets", "1", "-f", "avi", "pipe:1")
	err := streamVideoProcess(ctx, bin, options, capturepipe.ReadAVI, track, fps)
	if err != nil && ctx.Err() == nil && strings.Contains(err.Error(), "Unrecognized option 'fps_mode'") {
		options[len(args)] = "-vsync"
		return streamVideoProcess(ctx, bin, options, capturepipe.ReadAVI, track, fps)
	}
	return err
}
