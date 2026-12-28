package stream

import (
	"bytes"
	"strings"
	"testing"
)

func TestFileChunkWireFormat(t *testing.T) {
	payload := []byte{0, 0x80, 0xff}
	for _, kind := range []byte{FileChunkUpload, FileChunkDownload} {
		frame := EncodeFileChunk(kind, "A中", 0x1234, payload)
		want := []byte{kind, 4, 'A', 0xe4, 0xb8, 0xad, 0, 0, 0x12, 0x34, 0, 0x80, 0xff}
		if !bytes.Equal(frame, want) || !IsFileControl(frame) {
			t.Fatalf("bad chunk encoding %x", frame)
		}
		id, index, got, ok := DecodeFileChunk(frame)
		if !ok || id != "A中" || index != 0x1234 || !bytes.Equal(got, payload) {
			t.Fatalf("bad chunk decoding %q %d %x", id, index, got)
		}
	}
	for _, raw := range [][]byte{
		nil, {1}, {2, 1, 'x', 0, 0, 0, 0}, {1, 0, 0, 0, 0, 0, 1},
		{1, 1, 0xff, 0, 0, 0, 0, 1}, {2, 1, 'x', 0xff, 0xff, 0xff, 0xff, 1},
		append([]byte{1, 1, 'x', 0, 0, 0, 0}, make([]byte, FileChunkBytes+1)...),
		[]byte(`{"type":"file.chunk","data":"YQ=="}`),
	} {
		if _, _, _, ok := DecodeFileChunk(raw); ok {
			t.Fatalf("accepted malformed frame with %d bytes", len(raw))
		}
	}
	if EncodeFileChunk(FileChunkUpload, strings.Repeat("x", 256), 0, payload) != nil {
		t.Fatal("long ID wrapped the wire length")
	}
}
