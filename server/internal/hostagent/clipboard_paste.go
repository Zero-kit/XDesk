package hostagent

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// Explicit browser paste waits for the OS write, not just network delivery.
// Clipboard data may travel behind keyboard events on a separate relay queue.
func (ps *peerSession) pasteAck(id string, ok bool) {
	if id == "" || len(id) > 128 || ps.rootCtx == nil {
		return
	}
	msg, _ := json.Marshal(map[string]any{"type": "clipboard.ack", "paste_id": id, "ok": ok})
	ctx, cancel := context.WithTimeout(ps.rootCtx, 250*time.Millisecond)
	defer cancel()
	ps.sendControl(ctx, msg, false, true)
}

func (ps *peerSession) applyClipboardText(id, text string, write func(string) bool) {
	ok := text != "" && !strings.ContainsRune(text, 0) && write(text)
	if ok {
		hash := sha256Hex(text)
		ps.clipMu.Lock()
		ps.lastClipHash = hash
		ps.lastClipImgHash = ""
		ps.clipMu.Unlock()
	}
	ps.pasteAck(id, ok)
}

func (ps *peerSession) applyClipboardImage(id string, png []byte, hash string, write func([]byte) bool) {
	if len(png) == 0 {
		ps.pasteAck(id, false)
		return
	}
	ps.clipMu.Lock()
	same := ps.lastClipImgHash == hash
	ps.clipMu.Unlock()
	// A different app could have replaced the clipboard after the last sync.
	if same && id == "" {
		return
	}
	ok := write(png)
	if ok {
		ps.clipMu.Lock()
		ps.lastClipImgHash = hash
		ps.lastClipHash = ""
		ps.clipMu.Unlock()
	}
	ps.pasteAck(id, ok)
}
