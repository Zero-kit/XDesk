package stream

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestClipboardImageRoundTrip(t *testing.T) {
	for _, size := range []int{1, 2, 3, ClipboardImageChunk, ClipboardImageChunk + 1, MaxClipboardImage} {
		source := bytes.Repeat([]byte{0xab}, size)
		var c ClipboardImageAssembler
		var received []byte
		if !SendClipboardImage(source, "", func(raw []byte) bool {
			if len(raw) >= 65536 {
				t.Fatalf("message is %d bytes", len(raw))
			}
			var p struct {
				Type, ID, Hash, Data string
				Size, Chunks, Index  int
			}
			if json.Unmarshal(raw, &p) != nil {
				return false
			}
			if p.Type == "clipboard.image.start" {
				return c.Start(p.ID, p.Hash, p.Size, p.Chunks)
			}
			received, _, _ = c.Add(p.ID, p.Index, p.Data)
			return true
		}) || !bytes.Equal(received, source) {
			t.Fatalf("failed at %d bytes", size)
		}
	}
}

func TestClipboardImageRejectsBadLengthsAndGaps(t *testing.T) {
	var c ClipboardImageAssembler
	hash := string(bytes.Repeat([]byte{'0'}, 64))
	if c.Start("id", hash, MaxClipboardImage+1, 1) || c.Start("id", hash, 1, 2) {
		t.Fatal("bad header accepted")
	}
	for _, test := range []struct {
		i    int
		data string
	}{{0, "YWJj"}, {0, "AA=="}, {1, "YWI="}, {0, "YWI=YWI="}, {0, "@@@@@"}} {
		if !c.Start("id", hash, 2, 1) {
			t.Fatal("bad start")
		}
		if _, _, ok := c.Add("id", test.i, test.data); ok || c.buf != nil {
			t.Fatalf("accepted bad chunk %v", test)
		}
	}
	c.Start("id", string(bytes.Repeat([]byte{'0'}, 64)), 2, 1)
	if _, _, ok := c.Add("id", 0, "YWI="); ok {
		t.Fatal("accepted bad checksum")
	}
}
