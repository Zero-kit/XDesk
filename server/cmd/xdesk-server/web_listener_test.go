package main

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/stream"
)

func testWebListener(t *testing.T, web *webTLS, handler http.Handler) string {
	t.Helper()
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l, _ := web.listener(raw)
	s := &http.Server{Handler: handler, ReadHeaderTimeout: 2 * time.Second}
	done := make(chan error, 1)
	go func() { done <- s.Serve(l) }()
	t.Cleanup(func() {
		s.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})
	return raw.Addr().String()
}

func TestWebListenerSamePort(t *testing.T) {
	cert, key, leaf := localTLSFiles(t)
	t.Setenv("XDESK_TLS_CERT", cert)
	t.Setenv("XDESK_TLS_KEY", key)
	t.Setenv("XDESK_HTTPS_ONLY", "false")
	web, err := loadWebTLS()
	if err != nil {
		t.Fatal(err)
	}
	app := newTestServer(t)
	addr := testWebListener(t, web, app)
	// Browser speculative TCP connections cannot stop a later request.
	idle, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	cfg := &tls.Config{RootCAs: roots}
	client := http.Client{Transport: &http.Transport{TLSClientConfig: cfg.Clone(), ForceAttemptHTTP2: true}, Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	for _, scheme := range []string{"http", "https", "http", "https"} {
		resp, err := client.Get(scheme + "://" + addr + "/api/health")
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		secure := scheme == "https"
		if resp.StatusCode != 200 || (resp.TLS != nil) != secure || secure && resp.ProtoMajor != 2 {
			t.Fatal(scheme, resp.Status, resp.Proto)
		}
	}
	if err := checkWebHealth(addr); err != nil {
		t.Fatal(err)
	}
	// Both WebSocket protocols use one authenticated server and token store.
	base := "http://" + addr
	code, login := doJSON(t, "POST", base+"/api/auth/register", "", map[string]string{"setup_token": testSetupToken, "username": "sameport", "password": "test-password-fixture"})
	if code != 200 {
		t.Fatal(code)
	}
	token := login["token"].(string)
	code, _ = doJSON(t, "POST", base+"/api/devices/register", token, map[string]string{"id": "loopback_host", "name": "test", "os": "linux"})
	if code != 200 {
		t.Fatal(code)
	}
	dial := websocket.Dialer{TLSClientConfig: cfg, HandshakeTimeout: 2 * time.Second}
	hostToken := fixtureHostCredential(t, base, token, "loopback_host")
	for _, peer := range []struct{ endpoint, credential string }{
		{stream.HostSignalURL(base, "loopback_host"), hostToken},
		{stream.ControllerSignalURL("https://" + addr), token},
	} {
		c, _, err := dial.Dial(peer.endpoint, http.Header{"Authorization": {"Bearer " + peer.credential}})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		var msg signaling.Message
		if err := c.ReadJSON(&msg); err != nil || msg.Type != "ws.ready" {
			t.Fatal(msg, err)
		}
	}
	// A partial renewal must leave the last known-good pair live.
	prior := web.current.Load()
	data, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(key, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if web.reload() == nil || web.current.Load() != prior {
		t.Fatal("failed rotation replaced working key")
	}
	if err := checkWebHealth(addr); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(key, data, 0600); err != nil {
		t.Fatal(err)
	}
	if web.reload() != nil || web.current.Load() == prior {
		t.Fatal("certificate not refreshed")
	}
}

func TestWebTLSConfiguration(t *testing.T) {
	cert, key, _ := localTLSFiles(t)
	for _, tc := range []struct{ cert, key, only string }{
		{cert, "", "false"}, {"", key, "false"}, {key, cert, "true"}, {cert, key, "typo"},
	} {
		t.Setenv("XDESK_TLS_CERT", tc.cert)
		t.Setenv("XDESK_TLS_KEY", tc.key)
		t.Setenv("XDESK_HTTPS_ONLY", tc.only)
		if _, err := loadWebTLS(); err == nil {
			t.Fatal("accepted incomplete TLS settings", tc)
		}
	}
	autoWebEnv(t)
	web, err := loadWebTLS()
	if err != nil || !web.automatic {
		t.Fatal(web, err)
	}
	app := newTestServer(t)
	if err := checkWebHealth(testWebListener(t, web, app)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDESK_TLS_CERT", cert)
	t.Setenv("XDESK_TLS_KEY", key)
	t.Setenv("XDESK_HTTPS_ONLY", "true")
	web, err = loadWebTLS()
	if err != nil {
		t.Fatal(err)
	}
	addr := testWebListener(t, web, app)
	if err := checkWebHealth(addr); err != nil {
		t.Fatal(err)
	}
	client := http.Client{Timeout: time.Second}
	if resp, err := client.Get("http://" + addr + "/api/health"); err == nil {
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Fatal(resp.Status)
		}
	}
}

func TestWebTLSExternalRotation(t *testing.T) {
	autoWebEnv(t)
	replacement := mustLoadWebTLS(t)
	next := replacement.current.Load()
	certFile, keyFile, _ := localTLSFiles(t)
	t.Setenv("XDESK_TLS_CERT", certFile)
	t.Setenv("XDESK_TLS_KEY", keyFile)
	web := mustLoadWebTLS(t)
	prior := web.current.Load()
	addr := testWebListener(t, web, newTestServer(t))

	// The leaf and key can be installed in either order.
	if err := writeWebLeaf(web.certFile, next.Certificate[0]); err != nil {
		t.Fatal(err)
	}
	if err := web.reload(); err == nil || web.current.Load() != prior {
		t.Fatal("accepted a mismatched pair")
	}
	if err := checkWebHealth(addr); err == nil {
		t.Fatal("health check accepted the previous identity after replacing the certificate file")
	}
	key, err := os.ReadFile(replacement.keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(web.keyFile, key, 0600); err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		DNSNames:    []string{"*.example.test"},
		NotBefore:   time.Now().Add(-time.Hour),
		NotAfter:    time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	issue := func() {
		t.Helper()
		der, err := x509.CreateCertificate(rand.Reader, template, template, next.Leaf.PublicKey, next.PrivateKey)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeWebLeaf(web.certFile, der); err != nil {
			t.Fatal(err)
		}
	}
	issue()
	if err := web.reload(); err == nil || web.current.Load() != prior {
		t.Fatal("client-only certificate replaced the live server identity")
	}
	template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	template.DNSNames = nil
	issue()
	if err := web.reload(); err == nil || web.current.Load() != prior {
		t.Fatal("certificate without a SAN replaced the live server identity")
	}
	template.DNSNames = []string{"*.example.test"}
	template.NotAfter = time.Now().Add(-time.Minute)
	issue()
	if err := web.reload(); err == nil || web.current.Load() != prior {
		t.Fatal("expired certificate replaced the live server identity")
	}
	template.NotAfter = time.Now().Add(time.Hour)
	issue()
	if err := web.reload(); err != nil {
		t.Fatal(err)
	}
	if err := checkWebHealth(addr); err != nil {
		t.Fatal(err)
	}
}

func TestWebHealthResponse(t *testing.T) {
	autoWebEnv(t)
	web := mustLoadWebTLS(t)
	for _, response := range []string{"<html></html>", `{"status":"error"}`} {
		addr := testWebListener(t, web, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, response)
		}))
		if err := checkWebHealth(addr); err == nil {
			t.Fatalf("accepted an invalid health response %q", response)
		}
	}
}

func TestWebListenerCloseCancelsIdleReads(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l, _ := (&webTLS{}).listener(raw)
	defer l.Close()
	conn, err := net.Dial("tcp", raw.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	second, err := net.Dial("tcp", raw.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, err := second.Write([]byte("G")); err != nil {
		t.Fatal(err)
	}
	accepted, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	l.Close()
	conn.SetReadDeadline(time.Now().Add(time.Second))
	var b [1]byte
	if _, err := conn.Read(b[:]); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("still waiting for a first byte", err)
	}
	if _, err := l.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}

// Verify that encrypted signaling and media share the same live authorization
// state as an unencrypted host. This also exercises AV1 and HDR frame flags.
func TestWebListenerMixedRelay(t *testing.T) {
	autoWebEnv(t)
	web, err := loadWebTLS()
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(web.current.Load().Leaf)
	addr := testWebListener(t, web, newTestServer(t))
	exerciseDesktopRelay(t, "http://"+addr, "https://"+addr, &websocket.Dialer{
		TLSClientConfig: &tls.Config{RootCAs: roots}, HandshakeTimeout: 3 * time.Second,
	})
}
