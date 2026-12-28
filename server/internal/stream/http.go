package stream

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type serverTLSRoundTripper struct {
	strict   *http.Transport
	insecure *http.Transport
}

func (rt *serverTLSRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if isInsecureServerURL(req.URL) {
		return rt.insecure.RoundTrip(req)
	}
	return rt.strict.RoundTrip(req)
}

func (rt *serverTLSRoundTripper) CloseIdleConnections() {
	rt.strict.CloseIdleConnections()
	rt.insecure.CloseIdleConnections()
}

func newAPIClient() *http.Client {
	strict := http.DefaultTransport.(*http.Transport).Clone()
	insecure := http.DefaultTransport.(*http.Transport).Clone()
	insecure.TLSClientConfig = &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true,
	}
	return &http.Client{
		Transport: &serverTLSRoundTripper{
			strict:   strict,
			insecure: insecure,
		},
		Timeout: 10 * time.Second,
	}
}

var APIClient = newAPIClient()

type trustedProxyConfig struct {
	mode  string // "loopback" (default), "private", "all", "none", "list"
	cidrs []*net.IPNet
	ips   []net.IP
}

var (
	proxyCfgOnce sync.Once
	proxyCfg     trustedProxyConfig
)

func loadTrustedProxyConfig() trustedProxyConfig {
	proxyCfgOnce.Do(func() {
		raw := strings.TrimSpace(os.Getenv("XDESK_TRUSTED_PROXIES"))
		if raw == "" {
			proxyCfg = trustedProxyConfig{mode: "loopback"}
			return
		}
		lower := strings.ToLower(raw)
		switch lower {
		case "loopback", "private", "all", "none":
			proxyCfg = trustedProxyConfig{mode: lower}
			return
		}
		cfg := trustedProxyConfig{mode: "list"}
		for _, part := range strings.Split(raw, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			if _, cidr, err := net.ParseCIDR(p); err == nil {
				cfg.cidrs = append(cfg.cidrs, cidr)
				continue
			}
			if ip := net.ParseIP(p); ip != nil {
				cfg.ips = append(cfg.ips, ip)
			}
		}
		proxyCfg = cfg
	})
	return proxyCfg
}

func remoteAddrIP(r *http.Request) net.IP {
	if r == nil {
		return nil
	}
	raw := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	return net.ParseIP(strings.Trim(raw, "[]"))
}

// IsTrustedProxy reports whether r.RemoteAddr is allowed to supply X-Forwarded-* headers.
// By default (XDESK_TRUSTED_PROXIES unset), only loopback proxies (127.0.0.1 / ::1) are trusted.
func IsTrustedProxy(r *http.Request) bool {
	cfg := loadTrustedProxyConfig()
	switch cfg.mode {
	case "none":
		return false
	case "all":
		return true
	}
	ip := remoteAddrIP(r)
	if ip == nil {
		return false
	}
	switch cfg.mode {
	case "loopback":
		return ip.IsLoopback()
	case "private":
		return ip.IsLoopback() || ip.IsPrivate()
	default:
		for _, allowed := range cfg.ips {
			if allowed.Equal(ip) {
				return true
			}
		}
		for _, cidr := range cfg.cidrs {
			if cidr.Contains(ip) {
				return true
			}
		}
		return false
	}
}

// ForwardedHost returns the first X-Forwarded-Host value only when the request arrived via a trusted proxy.
func ForwardedHost(r *http.Request) string {
	if r == nil || !IsTrustedProxy(r) {
		return ""
	}
	xfh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if xfh == "" {
		return ""
	}
	return strings.TrimSpace(strings.Split(xfh, ",")[0])
}

// ClientIP extracts the client's IP address, honoring X-Forwarded-For / X-Real-IP only from trusted proxies.
func ClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	if IsTrustedProxy(r) {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if first := strings.TrimSpace(strings.Split(xff, ",")[0]); first != "" {
				return first
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			return xri
		}
	}
	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

// AllowOrigin validates browser Origin headers for CORS and WebSocket upgrades across HTTP, signaling, and relay.
func AllowOrigin(r *http.Request, origin string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "tauri" || host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "tauri.localhost" {
		return true
	}
	if r != nil && strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if fwd := ForwardedHost(r); fwd != "" && strings.EqualFold(u.Host, fwd) {
		return true
	}
	return false
}
