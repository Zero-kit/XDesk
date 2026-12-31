package filetransfer

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"xdesk/server/internal/hostagent/controlwire"
)

func TestDownloadZIPStoresCompressedFilesAndRetriesAtLimit(t *testing.T) {
	source, temp := t.TempDir(), t.TempDir()
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("png payload"), 8192)...)
	for name, data := range map[string][]byte{"fixture.PNG": png, "renamed.png": png[8:], "log.txt": []byte("logs")} {
		if err := os.WriteFile(filepath.Join(source, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		limit  int64
		method uint16
	}{{1 << 20, zip.Store}, {int64(len(png)), zip.Deflate}} {
		path, _, err := zipDirToTempFile(t.Context(), source, temp, tc.limit)
		if err != nil {
			t.Fatal(err)
		}
		r, err := zip.OpenReader(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range r.File {
			want := uint16(zip.Deflate)
			if filepath.Base(f.Name) == "fixture.PNG" {
				want = tc.method
			}
			if f.Method != want {
				t.Errorf("%s method=%d, want %d", f.Name, f.Method, want)
			}
		}
		_ = r.Close()
		_ = os.Remove(path)
	}
	entries, err := os.ReadDir(temp)
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary archives: %v, %v", entries, err)
	}
}

func TestDownloadRateAndCancel(t *testing.T) {
	ps := &Session{rootCtx: context.Background()}
	old, cleanup := ps.registerFSGet("a", 0)
	ctx, done := ps.registerFSGet("a", 123)
	defer done()
	cleanup()
	if old.Err() == nil || ctx.Err() != nil {
		t.Fatal("replacement")
	}
	ps.Command("fs.get.rate", "a", &controlwire.Files{Rate: 524288})
	if ps.fsDownloads["a"].limiter.Limit() != 524288 {
		t.Fatal("rate change")
	}
	ps.Command("fs.get.cancel", "a", &controlwire.Files{})
	if ctx.Err() == nil || len(ps.fsDownloads) != 0 {
		t.Fatal("cancel")
	}
	if _, _, err := zipDirToTempFile(ctx, t.TempDir(), t.TempDir(), 512); err == nil {
		t.Fatal("cancelled zip completed")
	}
}

func TestDownloadCleanupAfterDisconnect(t *testing.T) {
	parent, disconnect := context.WithCancel(context.Background())
	ps := &Session{rootCtx: parent}
	ctx, cleanup := ps.registerFSGet("x", 123)
	disconnect()
	cleanup()
	if ctx.Err() == nil || len(ps.fsDownloads) != 0 {
		t.Fatal("disconnect left a registered download")
	}
}

func TestDownloadThrottleCanBeCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- waitForDownload(ctx, time.Hour) }()
	cancel()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("cancelled throttle allowed another chunk")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled throttle did not release its worker")
	}
}

func TestPacedDownloadResumeAndBackpressure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blocks")
	if err := os.WriteFile(path, make([]byte, 5*fsChunkBytes), 0600); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		var times []time.Duration
		var ps *Session
		var audit string
		start := time.Now()
		ps = New(t.Context(), false, Channel{
			Ready: func() bool { return len(times) != 2 || time.Since(start) >= 850*time.Millisecond },
			Reply: func([]byte) { t.Error("unexpected reply") },
			Send: func(_ context.Context, _ []byte, binary bool) bool {
				if binary {
					times = append(times, time.Since(start))
					if len(times) == 2 {
						ps.Command("fs.get.rate", "id", &controlwire.Files{Rate: 128 << 10})
					}
					time.Sleep(100 * time.Millisecond)
				}
				return true
			},
			Audit: func(event string) { audit = event },
		})
		defer ps.Close()
		ps.Command("fs.get", "id", &controlwire.Files{Path: path, Offset: fsChunkBytes, Rate: 1})()
		// One chunk immediately, 64 KiB/s floor, then 128 KiB/s. Backpressure
		// holds the third block until 850ms. Credit is limited to one chunk.
		want := []time.Duration{0, 500 * time.Millisecond, 850 * time.Millisecond, 1100 * time.Millisecond}
		if len(times) != len(want) || audit != "files.download.ok" {
			t.Fatal(times, audit)
		}
		for i, at := range times {
			if at != want[i] {
				t.Fatalf("got %v, want %v", times, want)
			}
		}
	})
}

func TestMediaZIPUsesBothNameAndContent(t *testing.T) {
	for ext, magic := range map[string]string{
		".mp4": "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom",
		".mkv": "\x1a\x45\xdf\xa3", ".webm": "\x1a\x45\xdf\xa3",
		".WEBP": "RIFF\x00\x00\x00\x00WEBPVP", ".mp3": "ID3",
	} {
		f, err := os.CreateTemp(t.TempDir(), "sample")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(magic); err != nil {
			t.Fatal(err)
		}
		if !alreadyCompressed(f, ext) || alreadyCompressed(f, ".txt") || alreadyCompressed(f, ".zip") {
			t.Error(ext)
		}
	}
}
