package encode

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Check both samples and bitstream metadata. Correct tags alone cannot undo
// a BT.601 conversion, and correct YUV alone can still lift midtones on macOS.
func TestDesktopSDRConversion(t *testing.T) {
	bin := os.Getenv("XDESK_TEST_FFMPEG")
	if bin == "" {
		t.Skip("set XDESK_TEST_FFMPEG to exercise desktop color conversion")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	run := func(src []byte, args ...string) ([]byte, string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, bin, append([]string{"-hide_banner", "-nostats"}, args...)...)
		var log bytes.Buffer
		cmd.Stdin, cmd.Stderr = bytes.NewReader(src), &log
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %s", err, log.String())
		}
		return out, log.String()
	}
	const size = 64
	var row []byte
	for _, bgr := range [][]byte{{0, 0, 0, 0}, {128, 128, 128, 0}, {255, 255, 255, 0}, {0, 0, 255, 0}} {
		row = append(row, bytes.Repeat(bgr, size/4)...)
	}
	raw := bytes.Repeat(row, size)
	for _, format := range []string{"yuv420p", "yuv444p"} {
		encoded, _ := run(raw, "-f", "rawvideo", "-pixel_format", "bgr0", "-video_size", "64x64", "-i", "pipe:0",
			"-vf", desktopIdleFilter(30, format), "-c:v", "libx264", "-preset", "ultrafast",
			"-tune", "zerolatency", "-x264-params", desktopX264Params, "-qp", "0", "-f", "h264", "pipe:1")
		yuv, info := run(encoded, "-f", "h264", "-i", "pipe:0", "-f", "rawvideo", "pipe:1")
		if !strings.Contains(info, format+"(tv, bt709/bt709/iec61966-2-1") || len(yuv) < size*size {
			t.Fatalf("unexpected %s stream: %s", format, info)
		}
		for i, want := range []int{16, 126, 235, 63} {
			if got := int(yuv[32*size+8+16*i]); got < want-1 || got > want+1 {
				t.Errorf("%s patch %d: Y=%d, want %d ±1", format, i, got, want)
			}
		}
	}
}
