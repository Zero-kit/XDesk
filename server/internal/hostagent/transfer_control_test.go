package hostagent

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDownloadRateAndCancel(t *testing.T) {
	a := new(Agent)
	ps := &peerSession{rootCtx: context.Background(), headless: true, toolMode: "files"}
	old, cleanup := ps.registerFSGet("a", 0)
	ctx, done := ps.registerFSGet("a", 123)
	defer done()
	cleanup()
	if old.Err() == nil || ctx.Err() != nil {
		t.Fatal("replacement")
	}
	a.handleControlPacket(ps, []byte(`{"type":"fs.get.rate","id":"a","rate":524288}`))
	if ps.fsDownloads["a"].rate != 524288 {
		t.Fatal("rate change")
	}
	a.handleControlPacket(ps, []byte(`{"type":"fs.get.cancel","id":"a"}`))
	if ctx.Err() == nil || len(ps.fsDownloads) != 0 {
		t.Fatal("cancel")
	}
	if _, _, err := zipDirToTempFile(ctx, t.TempDir(), t.TempDir(), 512); err == nil {
		t.Fatal("cancelled zip completed")
	}
}

func TestDownloadCleanupAfterDisconnect(t *testing.T) {
	parent, disconnect := context.WithCancel(context.Background())
	ps := &peerSession{rootCtx: parent}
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

func TestDesktopRelayFileBackpressure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ps := &peerSession{rootCtx: ctx, cancel: cancel, relayCtrlCh: make(chan []byte, 1)}
	a := new(Agent)
	for _, data := range []string{`{"id":"1","type":"fs.file.start"}`, `{"type":"file.ack"}`, `{"type":"file.probe.res"}`} {
		ps.relayCtrlCh <- []byte{0}
		done := make(chan struct{})
		go func() { a.sendCtrlJSON(ps, []byte(data)); close(done) }()
		select {
		case <-done:
			t.Fatal("dropped packet", data)
		case <-time.After(20 * time.Millisecond):
		}
		<-ps.relayCtrlCh
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("blocked after drain")
		}
		if len(ps.relayCtrlCh) != 1 || string(<-ps.relayCtrlCh) != "\x03"+data {
			t.Fatal("wrong relay packet", data)
		}
	}
	ps.relayCtrlCh <- []byte{0}
	for _, binary := range []bool{false, true} {
		dl, stop := context.WithCancel(ctx)
		done := make(chan bool, 1)
		go func() { done <- ps.sendControl(dl, []byte("data"), binary, true) }()
		select {
		case <-done:
			t.Fatal("did not block")
		case <-time.After(10 * time.Millisecond):
		}
		stop()
		select {
		case ok := <-done:
			if ok || ctx.Err() != nil {
				t.Fatal("cancellation did not stay local")
			}
		case <-time.After(time.Second):
			t.Fatal("stuck on cancelled download")
		}
	}
	done := make(chan struct{})
	go func() { a.sendCtrlJSON(ps, []byte(`{"type":"cursor.pos","name":"file.ack"}`)); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("unrelated control blocked")
	}
}

func TestDesktopDownloadWithSlowRelay(t *testing.T) {
	// A one-frame queue forces every chunk through the blocked send path.
	data := make([]byte, 32*fsChunkBytes+1)
	for i := range data {
		data[i] = byte(i * 73)
	}
	path := filepath.Join(t.TempDir(), "payload.bin")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, headless := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ps := &peerSession{rootCtx: ctx, cancel: cancel, headless: headless, toolMode: "files", relayCtrlCh: make(chan []byte, 1)}
		done := make(chan struct{})
		go func() {
			defer close(done)
			new(Agent).handleFSGet(ctx, ps, "x", path, 0)
		}()
		var got []byte
		for i := -1; i < 33; i++ {
			time.Sleep(time.Millisecond)
			var packet []byte
			select {
			case packet = <-ps.relayCtrlCh:
			case <-ctx.Done():
				t.Fatalf("headless=%t stalled at %d", headless, i)
			}
			if len(packet) < 2 || packet[0] != 3 {
				t.Fatal("missing control header")
			}
			if i >= 0 {
				if len(packet) < 8 || !bytes.Equal(packet[1:4], []byte{2, 1, 'x'}) || int(binary.BigEndian.Uint32(packet[4:8])) != i {
					t.Fatal("invalid chunk", i)
				}
				got = append(got, packet[8:]...)
				continue
			}
			var msg struct {
				Type, ID, SHA256 string
				Chunks           int
			}
			if err := json.Unmarshal(packet[1:], &msg); err != nil || msg.ID != "x" ||
				msg.Type != "fs.file.start" || msg.Chunks != 33 || !validTransferSHA(msg.SHA256) {
				t.Fatal("invalid file header", err)
			}
		}
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal("download did not finish")
		}
		if !bytes.Equal(got, data) {
			t.Fatal("file content changed")
		}
		cancel()
	}
}
