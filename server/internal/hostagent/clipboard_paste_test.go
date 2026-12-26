package hostagent

import (
	"encoding/json"
	"testing"
)

func TestPasteAckRequiresCompletedWrite(t *testing.T) {
	ps := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 3)}
	expect := func(id string, want bool) {
		t.Helper()
		select {
		case raw := <-ps.relayCtrlCh:
			var msg map[string]any
			if raw[0] != 3 || json.Unmarshal(raw[1:], &msg) != nil || msg["paste_id"] != id || msg["type"] != "clipboard.ack" || msg["ok"] != want {
				t.Fatalf("invalid acknowledgement: %q", raw)
			}
		default:
			t.Fatal("missing paste response")
		}
	}
	ps.applyClipboardText("bad", "before", func(string) bool { return false })
	expect("bad", false)
	if ps.lastClipHash != "" {
		t.Fatal("failed write cached")
	}
	ps.applyClipboardText("ok", "after", func(string) bool {
		if len(ps.relayCtrlCh) > 0 {
			t.Fatal("premature confirmation")
		}
		return true
	})
	expect("ok", true)
	ps.applyClipboardImage("invalid", nil, "", func([]byte) bool { t.Fatal("incomplete image"); return true })
	expect("invalid", false)
	ps.lastClipImgHash = "same"
	called := 0
	write := func([]byte) bool { called++; return true }
	ps.applyClipboardImage("", []byte{1}, "same", write)
	ps.applyClipboardImage("explicit", []byte{1}, "same", write)
	expect("explicit", true)
	if called != 1 || len(ps.relayCtrlCh) != 0 {
		t.Fatal("automatic sync repeated or explicit write skipped")
	}
}
