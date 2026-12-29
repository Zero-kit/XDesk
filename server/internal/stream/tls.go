package stream

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/gorilla/websocket"
)

// Each native sidecar is bound to one server. Pins cover just its HTTPS/WSS
// origin, including the port, and are never applied to other destinations.
type serverPin struct {
	origin string
	digest [sha256.Size]byte
}

var serverTLS atomic.Pointer[serverPin]

func canonicalServerHostPort(u *url.URL) (string, bool) {
	if u == nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "wss") {
		return "", false
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port), true
}

func activePin(u *url.URL) *serverPin {
	if pin := serverTLS.Load(); pin != nil {
		if origin, ok := canonicalServerHostPort(u); ok && pin.origin == origin {
			return pin
		}
	}
	return nil
}

func (pin *serverPin) config() *tls.Config {
	// The user-approved full leaf certificate replaces system roots for this
	// origin. VerifyConnection also runs on resumed TLS sessions.
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 || sha256.Sum256(state.PeerCertificates[0].Raw) != pin.digest {
				return errors.New("server TLS certificate fingerprint mismatch")
			}
			return nil
		},
	}
}

// SetPinnedServerTLS accepts only a SHA-256 hex digest of the leaf DER.
// An empty digest restores system trust. Invalid settings clear stale pins.
func SetPinnedServerTLS(serverURL, fingerprint string) (err error) {
	var next *serverPin
	defer func() {
		serverTLS.Store(next)
		APIClient.CloseIdleConnections()
	}()
	if fingerprint == "" {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(serverURL))
	if err != nil {
		return err
	}
	origin, ok := canonicalServerHostPort(u)
	if !ok {
		return errors.New("certificate pin requires an HTTPS/WSS server")
	}
	digest, err := hex.DecodeString(fingerprint)
	if err != nil || len(digest) != sha256.Size {
		return errors.New("invalid server certificate SHA-256 fingerprint")
	}
	next = &serverPin{origin: origin, digest: [sha256.Size]byte(digest)}
	return nil
}

// WSDialerForURL lets Gorilla negotiate TLS after any HTTP CONNECT tunnel.
// A custom NetDialTLSContext would instead attempt TLS with the proxy itself.
func WSDialerForURL(rawURL string) *websocket.Dialer {
	dialer := *websocket.DefaultDialer
	if u, err := url.Parse(rawURL); err == nil {
		if pin := activePin(u); pin != nil {
			dialer.TLSClientConfig = pin.config()
		}
	}
	return &dialer
}
