package capturepipe

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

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
		got, err := ReadAVI(r)
		if err != nil || string(got) != want {
			t.Fatalf("got %d bytes, want %d, err=%v", len(got), len(want), err)
		}
	}
}

func TestMultipartPipeDeliversLastFrame(t *testing.T) {
	const header = "--" + MultipartBoundary + "\r\nContent-Type: video/x-h264\r\nContent-Length: 5\r\n\r\n"
	wire := header + "\x00\x00\x01\x65\x80\r\n" + header + "\x00\x00\x01\x41\x80"
	r := bufio.NewReader(io.MultiReader(iotest.OneByteReader(strings.NewReader(wire)), quietPipe{}))
	for _, want := range []string{"\x00\x00\x01\x65\x80", "\x00\x00\x01\x41\x80"} {
		got, err := ReadMultipart(r)
		if err != nil || string(got) != want {
			t.Fatalf("got %x err=%v", got, err)
		}
	}
}

func TestMultipartPipeSynchronizesAndSkipsLongOptionalHeader(t *testing.T) {
	const frame = "\x00\x00\x01\x65\x80\r\n--" + MultipartBoundary
	wire := "Content-Length: 1\r\n\r\njunk\r\n--" + MultipartBoundary + "\r\n" +
		"X-Metadata: " + strings.Repeat("x", 70<<10) + "\r\n" +
		strings.Repeat("X-Optional: foo\r\n", 14) + "Content-Length: " + strconv.Itoa(len(frame)) + "\r\n\r\n" +
		frame + "\r\n--" + MultipartBoundary + "--\r\n"
	r := bufio.NewReaderSize(strings.NewReader(wire), 16)
	if got, err := ReadMultipart(r); err != nil || string(got) != frame {
		t.Fatalf("got %q, want %q, err=%v", got, frame, err)
	}
	if _, err := ReadMultipart(r); err != io.EOF {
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
		wire := "--" + MultipartBoundary + "\r\n" + tc.header + "\r\n\r\n"
		_, err := ReadMultipart(bufio.NewReader(strings.NewReader(wire)))
		if err == nil || !strings.Contains(err.Error(), tc.want) || len(err.Error()) > 180 {
			t.Fatalf("expected bounded error with %q, got %v", tc.want, err)
		}
	}
	_, err := ReadMultipart(bufio.NewReader(strings.NewReader("unterminated")))
	if !errors.Is(err, io.ErrUnexpectedEOF) || !strings.Contains(err.Error(), "unterminated") {
		t.Fatalf("expected truncated multipart input diagnostic, got %v", err)
	}
}

func TestCapturePipeRejectsMalformedSizes(t *testing.T) {
	for _, wire := range []string{"00dc" + string(binary.LittleEndian.AppendUint32(nil, stream.MaxVideoFrameSize+1)), "00dc\x06\x00\x00\x00xx", "LIST\x06\x00\x00\x00xx"} {
		if _, err := ReadAVI(bufio.NewReader(strings.NewReader(wire))); err == nil {
			t.Fatal("accepted malformed AVI packet")
		}
	}
	for _, size := range []string{"0", "-1", "bad", "33554433", "7"} {
		if _, err := ReadMultipart(bufio.NewReader(strings.NewReader("--" + MultipartBoundary + "\r\nContent-Length: " + size + "\r\n\r\nx"))); err == nil {
			t.Fatal("accepted malformed multipart packet", size)
		}
	}
}
