package hostagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"xdesk/server/internal/stream"

	"os"
	"strings"
	"testing"
)

func TestUploadResumeRejectsMissingOrShortPartial(t *testing.T) {
	dir := t.TempDir()
	const name = "transfer.bin"
	sha := strings.Repeat("a", 64)
	var receiver fileReceiver

	checkRejected := func() {
		t.Helper()
		if err := receiver.start("transfer", name, dir, fsChunkBytes+10, 1, fsChunkBytes, sha); err == nil || err.Error() != "file_resume_unavailable" {
			t.Fatalf("expected resume error, got %v", err)
		}
	}
	checkRejected()
	partial := resumablePartPath(dir, name, sha)
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatalf("missing partial was unexpectedly created: %v", err)
	}
	if err := os.WriteFile(partial, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	checkRejected()
	data, err := os.ReadFile(partial)
	if err != nil || string(data) != "abc" {
		t.Fatalf("resume changed the retained data: %q %v", data, err)
	}
}

func TestBinaryFileUploadResumeAndChecksum(t *testing.T) {
	dir := t.TempDir()
	a := new(Agent)
	ps := &peerSession{rootCtx: context.Background(), headless: true, toolMode: "files", relayCtrlCh: make(chan []byte, 8)}
	defer ps.fileRecv.close()
	prefix := bytes.Repeat([]byte{0x80}, fsChunkBytes)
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
	if ps.fileRecv.written != 0 || len(ps.relayCtrlCh) != 0 {
		t.Fatal("accepted JSON chunk")
	}
	a.handleControlPacket(ps, stream.EncodeFileChunk(stream.FileChunkUpload, "first", 0, prefix))
	ps.fileRecv.close()
	offset := ps.fileRecv.probe("transfer.bin", dir, int64(len(data)), sha)
	if offset != fsChunkBytes {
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
	if err := ps.fileRecv.start("bad", "bad.bin", dir, 1, 1, 0, ""); err == nil {
		t.Fatal("accepted missing checksum")
	}
	if err := ps.fileRecv.start("bad", "bad.bin", dir, 1, 1, 0, sha); err != nil {
		t.Fatal(err)
	}
	if done, _, err := ps.fileRecv.addChunk("bad", 0, []byte{1}); !done || err == nil {
		t.Fatal("accepted corrupt upload")
	}
}
