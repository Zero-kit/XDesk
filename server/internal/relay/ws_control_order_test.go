package relay

import (
	"bytes"
	"testing"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/stream"
)

func TestRelayClipboardTailCannotOvertakeChunk(t *testing.T) {
	p := &relayPeer{doneCh: make(chan struct{}), hiCh: make(chan relayMsg, 8), bulkCh: make(chan relayMsg, 8)}
	var frames [][]byte
	enqueue := func(raw []byte) bool {
		frames = append(frames, raw)
		return p.enqueue(websocket.BinaryMessage, append([]byte{3}, raw...), nil)
	}
	if !stream.SendClipboardImage(make([]byte, stream.ClipboardImageChunk+1), "", enqueue) || !enqueue([]byte(`{"text":"next","type":"clipboard.text"}`)) {
		t.Fatal("rejected clipboard")
	}
	if len(p.bulkCh) != 4 || len(p.hiCh) != 0 {
		t.Fatalf("split ordered clipboard: bulk=%d hi=%d", len(p.bulkCh), len(p.hiCh))
	}
	for _, raw := range frames {
		if !bytes.Equal((<-p.bulkCh).data[1:], raw) {
			t.Fatal("out of order")
		}
	}
	largeCursor := []byte(`{"type":"cursor.image","png":"` + string(bytes.Repeat([]byte("a"), 8192)) + `"}`)
	for _, raw := range [][]byte{largeCursor, []byte(`{"type":"cursor.image","hash":"x","cached":true}`), []byte(`{"type":"clipboard.prefs","clipboard_mode":"off"}`), []byte(`{"type":"key","vk":65,"down":false}`)} {
		if !enqueue(raw) || len(p.hiCh) != 1 || !bytes.Equal((<-p.hiCh).data[1:], raw) {
			t.Fatal("interactive control queued behind bulk transfer")
		}
	}
}
