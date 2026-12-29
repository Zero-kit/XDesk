package stream

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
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

func TestPinnedServerTLSToggle(t *testing.T) {
	t.Cleanup(func() { _ = SetPinnedServerTLS("", "") })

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
	if conn, _, err := WSDialerForURL(wsURL).DialContext(ctx, wsURL, nil); err == nil {
		conn.Close()
		t.Fatal("expected WSDialer to fail by default")
	}

	// Enabled for srv.URL: both HTTPS and WSS succeed.
	if err := SetPinnedServerTLS(srv.URL, fmt.Sprintf("%X", sha256.Sum256(srv.Certificate().Raw))); err != nil {
		t.Fatalf("SetPinnedServerTLS true: %v", err)
	}
	resp, err := APIClient.Get(srv.URL)
	if err != nil {
		t.Fatalf("expected APIClient.Get to succeed with pinning enabled: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}
	conn, _, err := WSDialerForURL(wsURL).DialContext(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("expected WSDialer to succeed with pinning enabled: %v", err)
	}
	conn.Close()

	// Rotation must retire the prior connection pool and reject the old leaf.
	if err := SetPinnedServerTLS(srv.URL, strings.Repeat("00", 32)); err != nil {
		t.Fatal(err)
	}
	if resp, err := APIClient.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("HTTPS accepted a different leaf certificate")
	}
	if c, _, err := WSDialerForURL(wsURL).DialContext(ctx, wsURL, nil); err == nil {
		c.Close()
		t.Fatal("WSS accepted a different leaf certificate")
	}

	// Enabled for a different origin must not affect srv.URL.
	if err := SetPinnedServerTLS("https://other.example:8443", strings.Repeat("0", 64)); err != nil {
		t.Fatalf("SetPinnedServerTLS other origin: %v", err)
	}
	if resp, err := APIClient.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected APIClient.Get to fail when pinning targets another origin")
	}
	if conn, _, err := WSDialerForURL(wsURL).DialContext(ctx, wsURL, nil); err == nil {
		conn.Close()
		t.Fatal("expected WSDialer to fail when pinning targets another origin")
	}

	// Disabled restores strict verification.
	if err := SetPinnedServerTLS(srv.URL, ""); err != nil {
		t.Fatalf("SetPinnedServerTLS false: %v", err)
	}
	if resp, err := APIClient.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected APIClient.Get to fail after disabling pinning")
	}
	if conn, _, err := WSDialerForURL(wsURL).DialContext(ctx, wsURL, nil); err == nil {
		conn.Close()
		t.Fatal("expected WSDialer to fail after disabling pinning")
	}
}

func TestSetPinnedServerTLSClearsOnError(t *testing.T) {
	t.Cleanup(func() { _ = SetPinnedServerTLS("", "") })

	for _, bad := range []string{"invalid", strings.Repeat("aa", 31), strings.Repeat("z", 64), strings.Repeat("ff", 33)} {
		if err := SetPinnedServerTLS("https://desk.example", bad); err == nil {
			t.Fatalf("accepted invalid digest %q", bad)
		}
	}
	if err := SetPinnedServerTLS("https://desk.example:8443", strings.Repeat("0", 64)); err != nil {
		t.Fatalf("SetPinnedServerTLS valid: %v", err)
	}
	if err := SetPinnedServerTLS("http://desk.example:8443", strings.Repeat("0", 64)); err == nil {
		t.Fatal("expected error for http:// URL")
	}
	if target := serverTLS.Load(); target != nil {
		t.Fatalf("expected stale pin to be cleared, got %v", *target)
	}

	if err := SetPinnedServerTLS("https://desk.example:8443", strings.Repeat("0", 64)); err != nil {
		t.Fatalf("SetPinnedServerTLS valid: %v", err)
	}
	if err := SetPinnedServerTLS("://bad-url", strings.Repeat("0", 64)); err == nil {
		t.Fatal("expected error for malformed URL")
	}
	if target := serverTLS.Load(); target != nil {
		t.Fatalf("expected stale pin to be cleared, got %v", *target)
	}
}

func TestPinnedServerTLSThroughConnectProxy(t *testing.T) {
	t.Cleanup(func() { _ = SetPinnedServerTLS("", "") })

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			up := websocket.Upgrader{}
			if conn, err := up.Upgrade(w, r, nil); err == nil {
				conn.Close()
			}
			return
		}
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
	client := &http.Client{
		Transport: &serverTLSRoundTripper{strict: strict},
		Timeout:   5 * time.Second,
	}
	defer client.CloseIdleConnections()

	if err := SetPinnedServerTLS(srv.URL, fmt.Sprintf("%X", sha256.Sum256(srv.Certificate().Raw))); err != nil {
		t.Fatalf("SetPinnedServerTLS: %v", err)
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
	d1.Proxy = http.ProxyURL(proxyURL)
	conn, _, err := d1.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if err := SetPinnedServerTLS(srv.URL, strings.Repeat("00", 32)); err != nil {
		t.Fatal(err)
	}
	d1 = WSDialerForURL(wsURL)
	d1.Proxy = http.ProxyURL(proxyURL)
	if conn, _, err = d1.Dial(wsURL, nil); err == nil {
		conn.Close()
		t.Fatal("proxied WSS did not enforce pin")
	}
	if resp, err := client.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("proxied HTTPS did not enforce pin")
	}
	d2 := WSDialerForURL(otherWSURL)
	if d2.TLSClientConfig != nil && d2.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("expected WSDialerForURL to enforce TLS verification for non-matching origin")
	}
}
