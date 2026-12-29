package viewer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativePreferenceFailureAfterCancellationDoesNotNotify(t *testing.T) {
	requested, respond := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(requested)
		<-respond
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	defer close(respond)
	t.Setenv("XDESK_TAURI_IPC", server.URL)
	t.Setenv("XDESK_TAURI_IPC_TOKEN", "fixture")
	var notices atomic.Int32
	s := NewSession(Config{}, Callbacks{OnNotice: func(string) { notices.Add(1) }})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.ctx = ctx
	s.saveNativePreferences(map[string]any{"fps": 60})
	select {
	case <-requested:
	case <-time.After(time.Second):
		t.Fatal("preference request did not reach the desktop")
	}
	cancel()
	s.preferenceWrites.drain()
	if notices.Load() != 0 {
		t.Fatal("failed preference save notified a canceled session")
	}
}
