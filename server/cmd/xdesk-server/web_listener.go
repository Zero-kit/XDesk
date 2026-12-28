package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// The dedicated TURN/TLS port has independent certificate settings.
type webTLS struct {
	certFile, keyFile string
	automatic         bool
	httpsOnly         bool
	current           atomic.Pointer[tls.Certificate]
}

func webDBPath() string { return envOr("XDESK_DB_PATH", "./data/xdesk.db") }

// Resolving paths must be side-effect free: the health probe cannot create
// an identity while the server is starting up.
func webTLSConfig() (*webTLS, error) {
	only, err := strconv.ParseBool(envOr("XDESK_HTTPS_ONLY", "false"))
	if err != nil {
		return nil, fmt.Errorf("XDESK_HTTPS_ONLY: %w", err)
	}
	w := &webTLS{certFile: envOr("XDESK_TLS_CERT", ""), keyFile: envOr("XDESK_TLS_KEY", ""), httpsOnly: only}
	if w.certFile == "" && w.keyFile == "" {
		w.automatic = true
		if db := webDBPath(); db != ":memory:" {
			w.certFile = filepath.Join(db+".tls", "cert.pem")
			w.keyFile = filepath.Join(db+".tls", "key.pem")
		}
		return w, nil
	}
	if w.certFile == "" || w.keyFile == "" {
		return nil, errors.New("set both XDESK_TLS_CERT and XDESK_TLS_KEY to enable HTTPS")
	}
	return w, nil
}

func loadWebTLS() (*webTLS, error) {
	w, err := webTLSConfig()
	if err != nil {
		return nil, err
	}
	if err := w.reload(); err != nil {
		return nil, err
	}
	return w, nil
}

// Only publish a complete pair. A renewal may replace the two files at
// different times. Never downgrade a listener if a rotation fails.
func (w *webTLS) reload() error {
	if w.automatic {
		return w.reloadSelfSigned(time.Now())
	}
	pair, err := tls.LoadX509KeyPair(w.certFile, w.keyFile)
	if err != nil {
		return err
	}
	if pair.Leaf == nil {
		pair.Leaf, err = x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return err
		}
	}
	// Check server authentication, validity and a usable SAN before publishing.
	probe := webProbeTLS(pair.Leaf)
	if _, err := pair.Leaf.Verify(x509.VerifyOptions{Roots: probe.RootCAs, DNSName: probe.ServerName}); err != nil {
		return fmt.Errorf("invalid web TLS certificate: %w", err)
	}
	w.current.Store(&pair)
	return nil
}

func (w *webTLS) logSelfSigned() {
	path := w.certFile
	if path == "" {
		path = "in memory"
	}
	log.Printf("[https] self-signed certificate (%s), verify before trusting: SHA-256=%X", path, sha256.Sum256(w.current.Load().Certificate[0]))
}

func (w *webTLS) watch(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if w.automatic && time.Until(w.current.Load().Leaf.NotAfter) > renewBefore {
				continue
			}
			if err := w.reload(); err != nil {
				log.Printf("[https] keeping previous certificate after renewal error: %v", err)
			} else if w.automatic {
				w.logSelfSigned()
			}
		}
	}
}

func (w *webTLS) listener(raw net.Listener) (net.Listener, string) {
	cfg := &tls.Config{
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"h2", "http/1.1"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return w.current.Load(), nil },
	}
	if w.httpsOnly {
		return tls.NewListener(raw, cfg), "HTTPS/WSS"
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &webListener{Listener: raw, ctx: ctx, cancel: cancel, ready: make(chan acceptedWebConn)}
	go l.dispatch(cfg)
	return l, "HTTP/WS + HTTPS/WSS"
}

// Read the first record byte outside Accept so an idle preconnect never
// stalls other clients. Return a real *tls.Conn to net/http for ALPN,
// Request.TLS, handshake timeouts and HTTP/2 support.
type webListener struct {
	net.Listener
	ctx    context.Context
	cancel context.CancelFunc
	ready  chan acceptedWebConn
}
type acceptedWebConn struct {
	conn net.Conn
	err  error
}

func (l *webListener) Accept() (net.Conn, error) {
	select {
	case r := <-l.ready:
		return r.conn, r.err
	case <-l.ctx.Done():
		return nil, net.ErrClosed
	}
}
func (l *webListener) Close() error { l.cancel(); return l.Listener.Close() }

func (l *webListener) dispatch(cfg *tls.Config) {
	pending := make(chan struct{}, 256)
	for {
		select {
		case <-l.ctx.Done():
			return
		case pending <- struct{}{}:
		}
		c, err := l.Listener.Accept()
		if err != nil {
			<-pending
			select {
			case <-l.ctx.Done():
				return
			case l.ready <- acceptedWebConn{err: err}:
			}
			if e, ok := err.(net.Error); !ok || !e.Temporary() {
				return
			}
			continue
		}
		go func() {
			defer func() { <-pending }()
			l.classify(c, cfg)
		}()
	}
}

func (l *webListener) classify(c net.Conn, cfg *tls.Config) {
	stop := context.AfterFunc(l.ctx, func() { c.Close() })
	p := &prefixedConn{Conn: c}
	err := c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err == nil {
		_, err = io.ReadFull(c, p.first[:])
	}
	if err == nil {
		err = c.SetReadDeadline(time.Time{})
	}
	if !stop() || err != nil {
		c.Close()
		return
	}
	var conn net.Conn = p
	if p.first[0] == 0x16 {
		conn = tls.Server(p, cfg)
	}
	select {
	case l.ready <- acceptedWebConn{conn: conn}:
	case <-l.ctx.Done():
		c.Close()
	}
}

type prefixedConn struct {
	net.Conn
	first    [1]byte
	consumed bool
}

func (c *prefixedConn) Read(p []byte) (int, error) {
	if !c.consumed {
		if len(p) == 0 {
			return 0, nil
		}
		c.consumed = true
		p[0] = c.first[0]
		return 1, nil
	}
	return c.Conn.Read(p)
}

// The probe dials the listener directly. Use the mounted leaf as its trust
// anchor and verify a SAN even when the certificate only covers a public name.
func webProbeTLS(leaf *x509.Certificate) *tls.Config {
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	name := "localhost"
	if len(leaf.DNSNames) > 0 {
		name = strings.Replace(leaf.DNSNames[0], "*", "health", 1)
	} else if len(leaf.IPAddresses) > 0 {
		name = leaf.IPAddresses[0].String()
	}
	return &tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS12}
}

func checkWebHealth(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	scheme := "http"
	tr := &http.Transport{DisableKeepAlives: true}
	web, err := webTLSConfig()
	if err != nil {
		return err
	}
	if web.certFile != "" {
		scheme = "https"
		leaf, err := readWebLeaf(web.certFile)
		if err != nil {
			return err
		}
		tr.TLSClientConfig = webProbeTLS(leaf)
	} else if web.httpsOnly {
		return errors.New("HTTPS-only probe needs a persistent database or an explicit certificate")
	}
	client := http.Client{Timeout: 4 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	endpoint := url.URL{Scheme: scheme, Host: net.JoinHostPort(host, port), Path: "/api/health"}
	resp, err := client.Get(endpoint.String())
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check: %s", resp.Status)
	}
	var result struct{ Status string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result); err != nil {
		return fmt.Errorf("health check: %w", err)
	}
	if result.Status != "ok" {
		return errors.New("health check: expected status ok")
	}
	return nil
}
