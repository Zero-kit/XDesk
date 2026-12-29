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

const (
	captureMultipartBoundary = "xdesk-frame"
	multipartLineLimit       = 8 << 10
	multipartHeaderBudget    = 256 << 10
	multipartLineCountLimit  = 64
)

// Keep only a bounded prefix of each line, and spend the same budget on
// discarded bytes so a malformed producer cannot stall the parser indefinitely.
func readMultipartLine(r *bufio.Reader, budget *int) (string, bool, error) {
	var prefix []byte
	oversize := false
	for {
		part, err := r.ReadSlice('\n')
		*budget -= len(part)
		if *budget < 0 {
			if len(prefix) == 0 {
				prefix = part
			}
			return "", false, fmt.Errorf("multipart headers exceed %d bytes near %.80q", multipartHeaderBudget, prefix)
		}
		if err == io.EOF && (len(part) != 0 || len(prefix) != 0) {
			if len(prefix) == 0 {
				prefix = part
			}
			return "", false, fmt.Errorf("unterminated multipart header line near %.80q: %w", prefix, io.ErrUnexpectedEOF)
		}
		if err != nil && err != bufio.ErrBufferFull {
			return "", false, err
		}
		if prefix == nil && err == nil && len(part) <= multipartLineLimit {
			return string(part), false, nil
		}
		keep := min(len(part), multipartLineLimit-len(prefix))
		prefix = append(prefix, part[:keep]...)
		oversize = oversize || keep < len(part)
		if err == nil {
			return string(prefix), oversize, nil
		}
	}
}

// Synchronize at the configured muxer boundary, then consume exactly one AU.
// Waiting for the next boundary after the payload would delay an idle desktop.
func readMultipartPacket(r *bufio.Reader) ([]byte, error) {
	const boundary = "--" + captureMultipartBoundary
	var inPart bool
	var lastField string
	size, budget := 0, multipartHeaderBudget
	for i := 0; i < multipartLineCountLimit; i++ {
		line, oversize, err := readMultipartLine(r, &budget)
		if err != nil {
			if err == io.EOF && (inPart || lastField != "") {
				return nil, fmt.Errorf("incomplete multipart headers near %.80q: %w", lastField, io.ErrUnexpectedEOF)
			}
			return nil, err
		}
		field := strings.TrimSpace(line)
		if field != "" {
			lastField = field[:min(len(field), 80)]
		}
		if !inPart {
			if !oversize && field == boundary+"--" {
				return nil, io.EOF
			}
			inPart = !oversize && field == boundary
			continue
		}
		key, value, hasValue := strings.Cut(field, ":")
		if hasValue && strings.EqualFold(strings.TrimSpace(key), "Content-Length") {
			if size != 0 {
				return nil, fmt.Errorf("duplicate multipart Content-Length near %.80q", field)
			}
			if oversize {
				return nil, fmt.Errorf("oversize multipart Content-Length near %.80q", field)
			}
			size, err = strconv.Atoi(strings.TrimSpace(value))
			if err != nil || size <= 0 || size > stream.MaxVideoFrameSize {
				return nil, fmt.Errorf("invalid multipart packet size near %.80q", field)
			}
		}
		if oversize {
			continue
		}
		if field == boundary || field == boundary+"--" {
			return nil, fmt.Errorf("multipart boundary before end of headers near %.80q", field)
		}
		if field == "" {
			if size == 0 {
				return nil, fmt.Errorf("missing multipart Content-Length near %.80q", lastField)
			}
			data := make([]byte, size)
			_, err := io.ReadFull(r, data)
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return data, err
		}
	}
	return nil, fmt.Errorf("multipart headers exceed %d lines near %.80q", multipartLineCountLimit, lastField)
}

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
		wait = autoAV1StartTimeout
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
	err := streamVideoProcess(ctx, bin, options, readAVIPacket, track, fps)
	if err != nil && ctx.Err() == nil && strings.Contains(err.Error(), "Unrecognized option 'fps_mode'") {
		options[len(args)] = "-vsync"
		return streamVideoProcess(ctx, bin, options, readAVIPacket, track, fps)
	}
	return err
}
