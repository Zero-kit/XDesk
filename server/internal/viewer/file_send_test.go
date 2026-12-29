package viewer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/relayqueue"
)

func uploadRelay(t *testing.T) (*Session, *websocket.Conn) {
	t.Helper()
	peer := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var upgrader websocket.Upgrader
		conn, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			peer <- conn
		}
	}))
	t.Cleanup(server.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewSession(Config{ParallelDirect: true}, Callbacks{})
	s.ctx, s.cancel = context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(s.Close)
	s.relayWS, s.transportMode = relayqueue.New(conn, &s.inputSent), "ws-relay"
	s.connected.Store(true)
	s.gotFirstFrame.Store(true)
	s.mainDisplay.Store(true)
	host := <-peer
	t.Cleanup(func() { _ = host.Close() })
	_ = host.SetReadDeadline(time.Now().Add(3 * time.Second))
	return s, host
}

func TestUploadHandoverWaitsForFileAck(t *testing.T) {
	data := append(make([]byte, fileSendChunkBytes), 0xff, 0, 0xfe)
	path := filepath.Join(t.TempDir(), "upload.bin")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, outcome := range []string{"saved", "rejected", "cancelled", "reconnected"} {
		t.Run(outcome, func(t *testing.T) {
			s, host := uploadRelay(t)
			ctx, cancel := context.WithCancel(s.ctx)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := s.SendFileToDirCtx(ctx, "A中", path, "", nil)
				done <- err
			}()
			read := func() []byte {
				t.Helper()
				kind, raw, err := host.ReadMessage()
				if err != nil || kind != websocket.BinaryMessage || len(raw) < 2 || raw[0] != 3 {
					t.Fatalf("invalid relay control %x: %v", raw, err)
				}
				return raw[1:]
			}
			var meta struct {
				Type, ID       string
				Offset, Chunks int
			}
			if json.Unmarshal(read(), &meta) != nil || meta.Type != "file.probe" || meta.ID != "A中" {
				t.Fatalf("missing probe: %+v", meta)
			}
			s.handleControlText([]byte(`{"type":"file.probe.res","id":"A中","offset":32768}`))
			if json.Unmarshal(read(), &meta) != nil || meta.Type != "file.start" || meta.Offset != fileSendChunkBytes || meta.Chunks != 1 {
				t.Fatalf("invalid resume: %+v", meta)
			}
			id, index, payload, ok := stream.DecodeFileChunk(read())
			if !ok || id != "A中" || index != 0 || !bytes.Equal(payload, data[fileSendChunkBytes:]) {
				t.Fatalf("wrong tail chunk %q %d %x", id, index, payload)
			}
			// The tail is queued at the relay. Standby must not overtake it.
			s.handleControlText([]byte(`{"type":"file.ack","id":"previous","ok":true}`))
			select {
			case err := <-done:
				t.Fatalf("upload finished without a matching ack: %v", err)
			case <-time.After(20 * time.Millisecond):
			}
			if s.nativeHandoverIdle() {
				t.Fatal("relay can enter standby with an unacknowledged tail")
			}
			switch outcome {
			case "saved":
				s.handleControlText([]byte(`{"type":"file.ack","id":"A中","ok":true}`))
			case "rejected":
				s.handleControlText([]byte(`{"type":"file.ack","id":"A中","ok":false,"error":"checksum"}`))
			case "cancelled":
				cancel()
				if json.Unmarshal(read(), &meta) != nil || meta.Type != "file.cancel" || meta.ID != "A中" {
					t.Fatal("missing upload cancellation")
				}
			case "reconnected":
				s.resetAttempt()
			}
			select {
			case err := <-done:
				if (err == nil) != (outcome == "saved") || outcome == "cancelled" && !errors.Is(err, context.Canceled) ||
					outcome == "rejected" && !strings.Contains(err.Error(), "checksum") {
					t.Fatalf("wrong upload result: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("upload did not finish")
			}
			if s.upload.Load() != nil || outcome != "reconnected" && !s.nativeHandoverIdle() {
				t.Fatal("finished upload blocked handover")
			}
		})
	}
}

func TestUploadUsesRouteAfterPromotion(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	direct := NewSession(Config{}, Callbacks{})
	upload := &fileUpload{id: "queued"}
	m := root.handover
	m.mu.Lock()
	// Promotion has passed the idle check but has not published its new route.
	started := make(chan *Session, 1)
	go func() { started <- root.beginUpload(upload) }()
	select {
	case <-started:
		m.mu.Unlock()
		t.Fatal("upload raced an in-progress handover")
	case <-time.After(20 * time.Millisecond):
	}
	m.active.Store(direct)
	m.mu.Unlock()
	select {
	case active := <-started:
		if active != direct || direct.upload.Load() != upload || root.upload.Load() != nil {
			t.Fatal("upload pinned the relay after promotion")
		}
	case <-time.After(time.Second):
		t.Fatal("promotion did not unblock upload")
	}
}

func TestUploadKeepsOpenedFileWhenPathIsReplaced(t *testing.T) {
	s, host := uploadRelay(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "upload.bin")
	original := bytes.Repeat([]byte{37}, fileSendChunkBytes+1)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.SendFileToDir("keep-file", path, "", nil)
		done <- err
	}()
	read := func() []byte {
		t.Helper()
		_, packet, err := host.ReadMessage()
		if err != nil || len(packet) < 2 || packet[0] != stream.RelayControl {
			t.Fatalf("missing control packet: %v", err)
		}
		return packet[1:]
	}
	var packet struct{ Type string }
	if err := json.Unmarshal(read(), &packet); err != nil || packet.Type != "file.probe" {
		t.Fatalf("expected file probe: %+v (%v)", packet, err)
	}
	if err := os.Rename(path, filepath.Join(dir, "original.bin")); err != nil {
		if os.IsPermission(err) {
			t.Skip("filesystem prevents replacing an open file")
		}
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{99}, len(original)), 0600); err != nil {
		t.Fatal(err)
	}
	s.handleControlText([]byte(`{"type":"file.probe.res","id":"keep-file","offset":0}`))
	if err := json.Unmarshal(read(), &packet); err != nil || packet.Type != "file.start" {
		t.Fatalf("expected file start: %+v (%v)", packet, err)
	}
	for i := 0; i < 2; i++ {
		id, index, payload, ok := stream.DecodeFileChunk(read())
		start := i * fileSendChunkBytes
		if !ok || id != "keep-file" || index != i || !bytes.Equal(payload, original[start:min(start+fileSendChunkBytes, len(original))]) {
			t.Fatalf("unexpected chunk %d of %q", index, id)
		}
	}
	s.handleControlText([]byte(`{"type":"file.ack","id":"keep-file","ok":true}`))
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
