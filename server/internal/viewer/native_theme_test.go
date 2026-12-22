package viewer

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestWatchViewerTheme(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/viewer-theme" || r.Header.Get("X-XDesk-IPC-Token") != "fixture" {
			t.Error("unexpected theme request")
			http.Error(w, "unexpected request", http.StatusUnauthorized)
			return
		}
		switch requests.Add(1) {
		case 1:
			w.WriteHeader(http.StatusNoContent)
		case 2:
			fmt.Fprint(w, `"  DaRK  "`)
		case 3:
			fmt.Fprint(w, `"dark"`)
		default:
			fmt.Fprint(w, `" SYSTEM "`)
		}
	}))
	defer server.Close()
	t.Setenv("XDESK_TAURI_IPC", server.URL)
	t.Setenv("XDESK_TAURI_IPC_TOKEN", "fixture")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	changed := make(chan viewerTheme, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchViewerTheme(ctx, themeLight, func(theme viewerTheme) { changed <- theme })
	}()
	for _, want := range []viewerTheme{themeDark, themeSystem} {
		select {
		case got := <-changed:
			if got != want {
				t.Fatalf("applied theme %d, want %d", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for theme %d", want)
		}
	}
	cancel()
	<-done
}
