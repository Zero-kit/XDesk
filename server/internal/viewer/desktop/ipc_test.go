package desktop

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOnlyDesktopLoopbackAndNoRedirect(t *testing.T) {
	t.Setenv("XDESK_TAURI_IPC_TOKEN", "fixture")
	for _, base := range []string{"http://example.org:80", "https://127.0.0.1:80", "http://127.0.0.1", "http://127.0.0.1:1/path", "http://127.0.0.1:1@other:2"} {
		t.Setenv("XDESK_TAURI_IPC", base)
		if Available() {
			t.Fatal("invalid desktop endpoint", base)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/open-tool" {
			t.Error("followed redirect or sent unsupported command")
			return
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	t.Setenv("XDESK_TAURI_IPC", srv.URL)
	if WindowRequest("/unlisted", nil) != 0 {
		t.Fatal("unexpected window request")
	}
	if WindowRequest("/open-tool", nil) != http.StatusTemporaryRedirect {
		t.Fatal("did not return original status")
	}
}
