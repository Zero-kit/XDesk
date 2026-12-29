package hostagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/controlwire"
	"xdesk/server/internal/stream"
)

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
	data := make([]byte, 32*stream.FileChunkBytes+1)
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
			files := new(Agent).fileSession(ps)
			defer files.Close()
			files.Command("fs.get", "x", &controlwire.Files{Path: path})()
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
				msg.Type != "fs.file.start" || msg.Chunks != 33 || msg.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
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

func TestBinaryFileUploadResumeAndChecksum(t *testing.T) {
	dir := t.TempDir()
	a := new(Agent)
	ps := &peerSession{rootCtx: context.Background(), headless: true, toolMode: "files", relayCtrlCh: make(chan []byte, 8)}
	ps.files = a.fileSession(ps)
	defer func() { ps.files.Close() }()
	prefix := bytes.Repeat([]byte{0x80}, stream.FileChunkBytes)
	data := append(prefix[:len(prefix):len(prefix)], 0xff)
	digest := sha256.Sum256(data)
	sha := hex.EncodeToString(digest[:])
	send := func(packet map[string]any) {
		raw, err := json.Marshal(packet)
		if err != nil {
			t.Fatal(err)
		}
		a.handleControlPacket(ps, raw)
	}
	start := func(id string, offset int64, chunks int) {
		send(map[string]any{"type": "file.start", "id": id, "dir": dir, "name": "transfer.bin", "size": len(data), "chunks": chunks, "offset": offset, "sha256": sha})
	}
	start("first", 0, 2)
	send(map[string]any{"type": "file.chunk", "id": "first", "index": 0, "data": "YQ=="})
	if len(ps.relayCtrlCh) != 0 {
		t.Fatal("accepted JSON chunk")
	}
	a.handleControlPacket(ps, stream.EncodeFileChunk(stream.FileChunkUpload, "first", 0, prefix))
	ps.files.Close()
	ps.files = a.fileSession(ps)
	send(map[string]any{"type": "file.probe", "id": "resume", "name": "transfer.bin", "dir": dir, "size": len(data), "sha256": sha})
	var reply struct{ Offset int64 }
	if len(ps.relayCtrlCh) == 0 || json.Unmarshal((<-ps.relayCtrlCh)[1:], &reply) != nil {
		t.Fatal("missing resume offset")
	}
	offset := reply.Offset
	if offset != stream.FileChunkBytes {
		t.Fatalf("resume offset = %d", offset)
	}
	start("resume", offset, 1)
	a.handleControlPacket(ps, stream.EncodeFileChunk(stream.FileChunkUpload, "resume", 0, data[offset:]))
	select {
	case raw := <-ps.relayCtrlCh:
		var ack struct {
			ID, Type, Path string
			OK             bool
		}
		if raw[0] != 3 || json.Unmarshal(raw[1:], &ack) != nil || ack.ID != "resume" || ack.Type != "file.ack" || !ack.OK {
			t.Fatalf("missing positive acknowledgement: %s", raw)
		}
		got, err := os.ReadFile(ack.Path)
		if err != nil || !bytes.Equal(data, got) {
			t.Fatalf("corrupt upload: %v", err)
		}
	default:
		t.Fatal("missing upload acknowledgement")
	}
}
