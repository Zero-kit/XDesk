package stream

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func TestSetInsecureServerTLSClearsOnError(t *testing.T) {
	t.Cleanup(func() { _ = SetInsecureServerTLS("", false) })

	if err := SetInsecureServerTLS("https://desk.example:8443", true); err != nil {
		t.Fatalf("SetInsecureServerTLS valid: %v", err)
	}
	if err := SetInsecureServerTLS("http://desk.example:8443", true); err == nil {
		t.Fatal("expected error for http:// URL")
	}
	if target := insecureServerHostPort.Load(); target != nil {
		t.Fatalf("expected stale insecure target to be cleared, got %q", *target)
	}

	if err := SetInsecureServerTLS("https://desk.example:8443", true); err != nil {
		t.Fatalf("SetInsecureServerTLS valid: %v", err)
	}
	if err := SetInsecureServerTLS("://bad-url", true); err == nil {
		t.Fatal("expected error for malformed URL")
	}
	if target := insecureServerHostPort.Load(); target != nil {
		t.Fatalf("expected stale insecure target to be cleared, got %q", *target)
	}
}

func TestInsecureServerTLSThroughConnectProxy(t *testing.T) {
	t.Cleanup(func() { _ = SetInsecureServerTLS("", false) })

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("proxied-ok"))
	}))
	defer srv.Close()

	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("other-ok"))
	}))
	defer other.Close()

	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen proxy: %v", err)
	}
	defer proxyLn.Close()

	go func() {
		for {
			clientConn, err := proxyLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				line, err := br.ReadString('\n')
				if err != nil {
					return
				}
				fields := strings.Fields(line)
				if len(fields) < 2 || fields[0] != http.MethodConnect {
					return
				}
				for {
					h, err := br.ReadString('\n')
					if err != nil || h == "\r\n" || h == "\n" {
						break
					}
				}
				upConn, err := net.DialTimeout("tcp", fields[1], 3*time.Second)
				if err != nil {
					_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer upConn.Close()
				_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(upConn, br); done <- struct{}{} }()
				go func() { _, _ = io.Copy(c, upConn); done <- struct{}{} }()
				<-done
			}(clientConn)
		}
	}()

	proxyURL, _ := url.Parse("http://" + proxyLn.Addr().String())
	strict := http.DefaultTransport.(*http.Transport).Clone()
	strict.Proxy = http.ProxyURL(proxyURL)
	insecure := http.DefaultTransport.(*http.Transport).Clone()
	insecure.Proxy = http.ProxyURL(proxyURL)
	insecure.TLSClientConfig = &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true,
	}
	client := &http.Client{
		Transport: &serverTLSRoundTripper{strict: strict, insecure: insecure},
		Timeout:   5 * time.Second,
	}
	defer client.CloseIdleConnections()

	if err := SetInsecureServerTLS(srv.URL, true); err != nil {
		t.Fatalf("SetInsecureServerTLS: %v", err)
	}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("expected proxied request to opted-in server to succeed: %v", err)
	}
	resp.Body.Close()

	if resp, err := client.Get(other.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected proxied request to non-matching server to fail TLS verification")
	}

	wsURL := "wss" + strings.TrimPrefix(srv.URL, "https") + "/ws"
	otherWSURL := "wss" + strings.TrimPrefix(other.URL, "https") + "/ws"
	d1 := WSDialerForURL(wsURL)
	if d1.TLSClientConfig == nil || !d1.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("expected WSDialerForURL to skip TLS verification for matching origin")
	}
	d2 := WSDialerForURL(otherWSURL)
	if d2.TLSClientConfig != nil && d2.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("expected WSDialerForURL to enforce TLS verification for non-matching origin")
	}
}
