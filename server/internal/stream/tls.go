package stream

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

var insecureServerHostPort atomic.Pointer[string]

func canonicalServerHostPort(u *url.URL) (string, bool) {
	if u == nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "wss" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", false
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(host, port), true
}

func isInsecureServerURL(u *url.URL) bool {
	target := insecureServerHostPort.Load()
	if target == nil {
		return false
	}
	canonical, ok := canonicalServerHostPort(u)
	return ok && canonical == *target
}

func isInsecureServerRawURL(rawURL string) bool {
	if insecureServerHostPort.Load() == nil {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	return isInsecureServerURL(u)
}

// SetInsecureServerTLS controls whether TLS certificate verification is skipped
// strictly for the configured HTTPS/WSS server origin (host:port).
func SetInsecureServerTLS(serverURL string, insecure bool) error {
	// Always clear any previously allowed origin first so validation errors
	// never leave a stale host opted in.
	insecureServerHostPort.Store(nil)
	APIClient.CloseIdleConnections()

	rawURL := strings.TrimSpace(serverURL)
	if !insecure || rawURL == "" {
		return nil
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid server URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "wss" {
		return errors.New("insecure TLS setting requires https or wss server URL")
	}
	if strings.ToLower(u.Hostname()) == "" {
		return errors.New("missing server hostname")
	}
	canonical, ok := canonicalServerHostPort(u)
	if !ok {
		return errors.New("invalid server URL")
	}
	insecureServerHostPort.Store(&canonical)
	APIClient.CloseIdleConnections()
	return nil
}

// DialTLSContext enforces standard system trust by default and skips
// certificate verification only for the opted-in server host:port.
func DialTLSContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	canonical := net.JoinHostPort(strings.ToLower(host), port)

	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}
	if net.ParseIP(host) == nil {
		tlsCfg.ServerName = host
	}
	if target := insecureServerHostPort.Load(); target != nil && canonical == *target {
		tlsCfg.InsecureSkipVerify = true
	}

	dialer := &tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 10 * time.Second},
		Config:    tlsCfg,
	}
	return dialer.DialContext(ctx, network, addr)
}

// WSDialer returns a WebSocket dialer using DialTLSContext.
func WSDialer() *websocket.Dialer {
	dialer := *websocket.DefaultDialer
	dialer.NetDialTLSContext = DialTLSContext
	return &dialer
}

// WSDialerForURL returns a WebSocket dialer that honors the opted-in server
// origin for both direct connections and HTTP(S) CONNECT proxies.
func WSDialerForURL(rawURL string) *websocket.Dialer {
	dialer := WSDialer()
	if isInsecureServerRawURL(rawURL) {
		dialer.TLSClientConfig = &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true,
		}
	}
	return dialer
}
