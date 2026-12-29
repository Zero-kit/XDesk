package filetransfer

import (
	"context"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/controlwire"
)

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
	if ps.fsDownloads["a"].rate != 524288 {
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
