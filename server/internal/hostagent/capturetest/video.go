// Package capturetest supplies optional FFmpeg test vectors.
package capturetest

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

func SyntheticVideo(t *testing.T, in []byte, args ...string) []byte {
	t.Helper()
	bin := os.Getenv("XDESK_TEST_FFMPEG")
	if bin == "" {
		t.Skip("set XDESK_TEST_FFMPEG for synthetic encoder vectors")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append([]string{"-loglevel", "error", "-nostdin", "-threads", "1", "-filter_threads", "1"}, args...)...)
	cmd.Stdin = bytes.NewReader(in)
	var logs bytes.Buffer
	cmd.Stderr = &logs
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, logs.String())
	}
	return out
}
