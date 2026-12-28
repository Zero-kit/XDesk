package hostagent

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
	"xdesk/server/internal/stream"
)

// Linux capture processes use local framing only. The transport still gets
// the original Annex B access units, including every slice of large pictures.
// Waiting for another NAL start code can hold the last update indefinitely.
func readAVIPacket(r *bufio.Reader) ([]byte, error) {
	// FFmpeg and wf-recorder both support AVI on a non-seekable pipe, including
	// FFmpeg releases that predate -stats_mux_pre. Walk RIFF chunks rather than
	// searching for a magic string that may also occur inside a header or slice.
	var header [8]byte
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return nil, err
		}
		tag := string(header[:4])
		n := int64(binary.LittleEndian.Uint32(header[4:]))
		if tag == "RIFF" || tag == "LIST" {
			// Container lengths may be unknown (0xffffffff). Only consume
			// the four-byte type; the following chunks carry their own sizes.
			if _, err := r.Discard(4); err != nil {
				return nil, err
			}
			continue
		}
		if n > stream.MaxVideoFrameSize {
			return nil, fmt.Errorf("oversize AVI chunk %q (%d bytes)", tag, n)
		}
		// VFR gaps produce empty chunks. Skip them without transmitting
		// duplicate pictures. RIFF pads odd-sized chunks to two bytes.
		if n == 0 || (tag != "00dc" && tag != "00db") {
			if _, err := r.Discard(int(n + n%2)); err != nil {
				return nil, err
			}
			continue
		}
		data := make([]byte, n+n%2)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, err
		}
		return data[:n], nil
	}
}

// multipartmux emits one length-prefixed part per AU-aligned GStreamer buffer.
// A MIME boundary scanner alone would still wait for the *next* picture.
func readMultipartPacket(r *bufio.Reader) ([]byte, error) {
	size := 0
	for i := 0; i < 12; i++ {
		line, err := r.ReadSlice('\n')
		if err != nil {
			return nil, err
		}
		field := strings.TrimSpace(string(line))
		if field == "" && size > 0 {
			data := make([]byte, size)
			_, err := io.ReadFull(r, data)
			return data, err
		}
		if key, value, ok := strings.Cut(field, ":"); ok && strings.EqualFold(key, "Content-Length") {
			size, err = strconv.Atoi(strings.TrimSpace(value))
			if err != nil || size <= 0 || size > stream.MaxVideoFrameSize {
				return nil, fmt.Errorf("invalid multipart packet size %q", value)
			}
		}
	}
	return nil, fmt.Errorf("missing multipart packet size")
}

// Keep startup diagnostics bounded even on long-running captures.
type captureLog struct{ text strings.Builder }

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
	wait := 5 * time.Second
	if ctrl := controls(ctx); ctrl.autoAV1 && ctrl.av1 && len(args) >= 2 && args[len(args)-2] == "ivf" {
		wait = autoAV1StartTimeout
	}
	timeout := time.AfterFunc(wait, cancel)
	r := bufio.NewReaderSize(stdout, 64<<10)
	frame, err := read(r)
	timedOut := !timeout.Stop()
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	for err == nil && child.Err() == nil {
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
	if err != nil {
		cancel()
	}
	shutdown := time.AfterFunc(time.Second, cancel)
	waitErr := cmd.Wait()
	shutdown.Stop()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if timedOut {
		return fmt.Errorf("capture process timed out before its first frame")
	}
	if err == nil {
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
	err := streamVideoProcess(ctx, bin, options, readAVIPacket, track, fps)
	if err != nil && ctx.Err() == nil && strings.Contains(err.Error(), "Unrecognized option 'fps_mode'") {
		options[len(args)] = "-vsync"
		return streamVideoProcess(ctx, bin, options, readAVIPacket, track, fps)
	}
	return err
}
