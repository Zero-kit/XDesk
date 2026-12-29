package desktop

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativePreferenceWritesAreOrderedAndCoalesced(t *testing.T) {
	first := make(chan struct{})
	release := make(chan struct{})
	var unblock sync.Once
	var mu sync.Mutex
	var writes []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Stream map[string]any }
		if r.URL.Path != "/viewer-preferences" || r.Header.Get("X-XDesk-IPC-Token") != "fixture" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("bad preferences request")
		}
		mu.Lock()
		writes = append(writes, body.Stream)
		n := len(writes)
		mu.Unlock()
		if n == 1 {
			close(first)
			<-release
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	defer unblock.Do(func() { close(release) })
	t.Setenv("XDESK_TAURI_IPC", server.URL)
	t.Setenv("XDESK_TAURI_IPC_TOKEN", "fixture")
	var prefs Preferences
	var failures atomic.Int32
	save := func(patch map[string]any) { prefs.Save("device", patch, func() { failures.Add(1) }) }
	save(map[string]any{"quality": "original"})
	select {
	case <-first:
	case <-time.After(2 * time.Second):
		t.Fatal("no preference write")
	}
	save(map[string]any{"quality": "balanced", "fpsCap": 120})
	save(map[string]any{"quality": "eco"})
	unblock.Do(func() { close(release) })
	prefs.Drain()
	if got := failures.Load(); got != 1 {
		t.Fatalf("one failed coalesced save produced %d callbacks", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(writes) != 2 || writes[0]["quality"] != "original" || writes[1]["quality"] != "eco" || writes[1]["fpsCap"] != float64(120) {
		t.Fatalf("writes: %#v", writes)
	}
}
