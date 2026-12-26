package stream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestInsecureServerTLSToggle(t *testing.T) {
	t.Cleanup(func() { _ = SetInsecureServerTLS("", false) })

	upgrader := websocket.Upgrader{
		CheckOrigin: func(*http.Request) bool { return true },
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteMessage(websocket.TextMessage, []byte("ok"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	wsURL := "wss" + strings.TrimPrefix(srv.URL, "https") + "/ws"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Default (off): both HTTPS and WSS must reject the self-signed certificate.
	if resp, err := APIClient.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected APIClient.Get to fail by default")
	}
	if conn, _, err := WSDialer().DialContext(ctx, wsURL, nil); err == nil {
		conn.Close()
		t.Fatal("expected WSDialer to fail by default")
	}

	// Enabled for srv.URL: both HTTPS and WSS succeed.
	if err := SetInsecureServerTLS(srv.URL, true); err != nil {
		t.Fatalf("SetInsecureServerTLS true: %v", err)
	}
	resp, err := APIClient.Get(srv.URL)
	if err != nil {
		t.Fatalf("expected APIClient.Get to succeed with insecure TLS enabled: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}
	conn, _, err := WSDialer().DialContext(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("expected WSDialer to succeed with insecure TLS enabled: %v", err)
	}
	conn.Close()

	// Enabled for a different origin must not affect srv.URL.
	if err := SetInsecureServerTLS("https://other.example:8443", true); err != nil {
		t.Fatalf("SetInsecureServerTLS other origin: %v", err)
	}
	if resp, err := APIClient.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected APIClient.Get to fail when insecure TLS targets another origin")
	}
	if conn, _, err := WSDialer().DialContext(ctx, wsURL, nil); err == nil {
		conn.Close()
		t.Fatal("expected WSDialer to fail when insecure TLS targets another origin")
	}

	// Disabled restores strict verification.
	if err := SetInsecureServerTLS(srv.URL, false); err != nil {
		t.Fatalf("SetInsecureServerTLS false: %v", err)
	}
	if resp, err := APIClient.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected APIClient.Get to fail after disabling insecure TLS")
	}
	if conn, _, err := WSDialer().DialContext(ctx, wsURL, nil); err == nil {
		conn.Close()
		t.Fatal("expected WSDialer to fail after disabling insecure TLS")
	}
}
