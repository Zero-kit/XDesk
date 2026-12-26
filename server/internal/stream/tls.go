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

// SetInsecureServerTLS controls whether TLS certificate verification is skipped
// strictly for the configured HTTPS/WSS server origin (host:port).
func SetInsecureServerTLS(serverURL string, insecure bool) error {
	rawURL := strings.TrimSpace(serverURL)
	if !insecure || rawURL == "" {
		insecureServerHostPort.Store(nil)
		APIClient.CloseIdleConnections()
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
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return errors.New("missing server hostname")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	canonical := net.JoinHostPort(host, port)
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
