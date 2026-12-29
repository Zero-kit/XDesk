package hostagent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"xdesk/server/internal/stream"
)

// The desktop may stay quiet after this packet. Never require a byte of the
// next packet, or an EOF, to finish it.
type quietPipe struct{}

func (quietPipe) Read([]byte) (int, error) { panic("read beyond the last complete picture") }

func TestAVIPipeDeliversLastFrame(t *testing.T) {
	var wire bytes.Buffer
	chunk := func(tag string, size uint32, data string) {
		wire.WriteString(tag)
		wire.Write(binary.LittleEndian.AppendUint32(nil, size))
		wire.WriteString(data)
	}
	chunk("RIFF", 0xffffffff, "AVI ")
	chunk("LIST", 16, "hdrl")
	chunk("avih", 4, "00dc")
	chunk("JUNK", 1, "x\x00")
	chunk("LIST", 0xffffffff, "movi")
	frame := "\x00\x00\x00\x01\x67\x01\x00\x00\x01\x68\x01\x00\x00\x01\x65\x80" + strings.Repeat("x", 120000)
	chunk("00dc", uint32(len(frame)), frame)
	chunk("00dc", 0, "")
	chunk("00dc", 5, "\x00\x00\x01\x41\x80\x00")
	r := bufio.NewReader(io.MultiReader(iotest.HalfReader(&wire), quietPipe{}))
	for _, want := range []string{frame, "\x00\x00\x01\x41\x80"} {
		got, err := readAVIPacket(r)
		if err != nil || string(got) != want {
			t.Fatalf("got %d bytes, want %d, err=%v", len(got), len(want), err)
		}
	}
}

func TestMultipartPipeDeliversLastFrame(t *testing.T) {
	const header = "--" + captureMultipartBoundary + "\r\nContent-Type: video/x-h264\r\nContent-Length: 5\r\n\r\n"
	wire := header + "\x00\x00\x01\x65\x80\r\n" + header + "\x00\x00\x01\x41\x80"
	r := bufio.NewReader(io.MultiReader(iotest.OneByteReader(strings.NewReader(wire)), quietPipe{}))
	for _, want := range []string{"\x00\x00\x01\x65\x80", "\x00\x00\x01\x41\x80"} {
		got, err := readMultipartPacket(r)
		if err != nil || string(got) != want {
			t.Fatalf("got %x err=%v", got, err)
		}
	}
}

func TestMultipartPipeSynchronizesAndSkipsLongOptionalHeader(t *testing.T) {
	const frame = "\x00\x00\x01\x65\x80\r\n--" + captureMultipartBoundary
	wire := "Content-Length: 1\r\n\r\njunk\r\n--" + captureMultipartBoundary + "\r\n" +
		"X-Metadata: " + strings.Repeat("x", 70<<10) + "\r\n" +
		strings.Repeat("X-Optional: foo\r\n", 14) + "Content-Length: " + strconv.Itoa(len(frame)) + "\r\n\r\n" +
		frame + "\r\n--" + captureMultipartBoundary + "--\r\n"
	r := bufio.NewReaderSize(strings.NewReader(wire), 16)
	if got, err := readMultipartPacket(r); err != nil || string(got) != frame {
		t.Fatalf("got %q, want %q, err=%v", got, frame, err)
	}
	if _, err := readMultipartPacket(r); err != io.EOF {
		t.Fatalf("closing boundary yielded %v", err)
	}
}

func TestMultipartPipeBoundsHeaderDiagnostics(t *testing.T) {
	for _, tc := range []struct{ header, want string }{
		{"Content-Length: " + strings.Repeat("x", 70<<10), "oversize multipart Content-Length"},
		{"X-Stuck: " + strings.Repeat("x", multipartHeaderBudget), "multipart headers exceed 262144 bytes near \"X-Stuck:"},
		{strings.Repeat("X-Optional: foo\r\n", 64), "multipart headers exceed 64 lines near \"X-Optional:"},
		{"Content-Type: video/x-h264", "missing multipart Content-Length near \"Content-Type: video/x-h264"},
		{"Content-Length: 1\r\nContent-Length: 2", "duplicate multipart Content-Length"},
	} {
		wire := "--" + captureMultipartBoundary + "\r\n" + tc.header + "\r\n\r\n"
		_, err := readMultipartPacket(bufio.NewReader(strings.NewReader(wire)))
		if err == nil || !strings.Contains(err.Error(), tc.want) || len(err.Error()) > 180 {
			t.Fatalf("expected bounded error with %q, got %v", tc.want, err)
		}
	}
	_, err := readMultipartPacket(bufio.NewReader(strings.NewReader("unterminated")))
	if !errors.Is(err, io.ErrUnexpectedEOF) || !strings.Contains(err.Error(), "unterminated") {
		t.Fatalf("expected truncated multipart input diagnostic, got %v", err)
	}
}

func TestCapturePipeRejectsMalformedSizes(t *testing.T) {
	for _, wire := range []string{"00dc" + string(binary.LittleEndian.AppendUint32(nil, stream.MaxVideoFrameSize+1)), "00dc\x06\x00\x00\x00xx", "LIST\x06\x00\x00\x00xx"} {
		if _, err := readAVIPacket(bufio.NewReader(strings.NewReader(wire))); err == nil {
			t.Fatal("accepted malformed AVI packet")
		}
	}
	for _, size := range []string{"0", "-1", "bad", "33554433", "7"} {
		if _, err := readMultipartPacket(bufio.NewReader(strings.NewReader("--" + captureMultipartBoundary + "\r\nContent-Length: " + size + "\r\n\r\nx"))); err == nil {
			t.Fatal("accepted malformed multipart packet", size)
		}
	}
}

func TestCapturePipeFirstFrameTimeoutIncludesStderr(t *testing.T) {
	const diagnostic = "fixture: capture permission denied"
	if len(os.Args) > 2 && os.Args[len(os.Args)-2] == "ivf" {
		_, _ = os.Stderr.WriteString(diagnostic + "\n")
		time.Sleep(20 * time.Second)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, captureControlKey{}, captureControl{autoAV1: true, av1: true})
	args := []string{"-test.run=^TestCapturePipeFirstFrameTimeoutIncludesStderr$", "--", "ivf", "pipe:1"}
	err := streamVideoProcess(ctx, os.Args[0], args, readAVIPacket, &recordingSampleWriter{}, 60)
	if err == nil || !strings.Contains(err.Error(), "timed out before its first frame") ||
		!strings.Contains(err.Error(), diagnostic) {
		t.Fatalf("expected first-frame timeout with stderr, got %v", err)
	}
}

func TestCapturePipeCancelIdleProducer(t *testing.T) {
	const helper = "xdesk-quiet-video-source"
	if os.Args[len(os.Args)-1] == helper {
		_, _ = os.Stdout.WriteString("00dc\x06\x00\x00\x00\x00\x00\x00\x01\x41\x80")
		time.Sleep(20 * time.Second)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	w := &recordingSampleWriter{}
	// Stop immediately after the only frame. A parser that waits for another
	// picture before delivery will hit its startup timeout instead.
	track := &confirmedWriter{SampleWriter: w, confirm: func([]byte) { cancel() }}
	args := []string{"-test.run=^TestCapturePipeCancelIdleProducer$", "-test.v=false", "--", helper}
	err := streamVideoProcess(ctx, os.Args[0], args, readAVIPacket, track, 60)
	if !errors.Is(err, context.Canceled) || len(w.samples) != 1 {
		t.Fatalf("received %d frames, err=%v", len(w.samples), err)
	}
}

func TestFFmpegVFRPipe(t *testing.T) {
	bin := os.Getenv("XDESK_TEST_FFMPEG")
	if bin == "" {
		t.Skip("set XDESK_TEST_FFMPEG to exercise real VFR capture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	w := &recordingSampleWriter{}
	args := []string{"-hide_banner", "-nostats", "-loglevel", "error", "-f", "lavfi", "-i", "color=duration=2:size=1280x720:rate=60", "-c:v", "libx264", "-tune", "zerolatency", "-bf", "0", "-vf", idleFilter(60), "-force_key_frames", idleKeyframes}
	if err := streamFFmpegH264(ctx, bin, args, w, 60); err != nil {
		t.Fatal(err)
	}
	if len(w.samples) != 2 || !decoderReady(w.samples[0], false) || !bytes.HasPrefix(w.samples[1], []byte{0, 0, 0, 1}) {
		t.Fatalf("expected two complete Annex B pictures for 120 identical inputs, got %d", len(w.samples))
	}
}
