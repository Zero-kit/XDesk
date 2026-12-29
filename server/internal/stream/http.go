package stream

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type serverTLSRoundTripper struct {
	strict *http.Transport
	mu     sync.Mutex
	pinned *http.Transport
	pin    *serverPin
}

// Keep separate pools for each trust decision. A rotated certificate cannot
// inherit a connection authenticated against an earlier pin.
func (rt *serverTLSRoundTripper) transport(u *url.URL) *http.Transport {
	pin := activePin(u)
	if pin == nil {
		return rt.strict
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.pin != pin {
		if rt.pinned != nil {
			rt.pinned.CloseIdleConnections()
		}
		rt.pinned = rt.strict.Clone()
		rt.pinned.TLSClientConfig = pin.config()
		rt.pin = pin
	}
	return rt.pinned
}

func (rt *serverTLSRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return rt.transport(req.URL).RoundTrip(req)
}

func (rt *serverTLSRoundTripper) CloseIdleConnections() {
	rt.strict.CloseIdleConnections()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.pinned != nil {
		rt.pinned.CloseIdleConnections()
	}
}

func newAPIClient() *http.Client {
	return &http.Client{
		Transport:     &serverTLSRoundTripper{strict: http.DefaultTransport.(*http.Transport).Clone()},
		Timeout:       10 * time.Second,
		CheckRedirect: checkAPIRedirect,
	}
}

func checkAPIRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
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
	return loadTrustedProxyConfig().trusts(remoteAddrIP(r))
}

func (cfg trustedProxyConfig) trusts(ip net.IP) bool {
	if ip == nil {
		return false
	}
	switch cfg.mode {
	case "none":
		return false
	case "all":
		return true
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

// ClientIP returns the nearest untrusted address in the forwarding chain.
func ClientIP(r *http.Request) string {
	return clientIP(r, loadTrustedProxyConfig())
}

func clientIP(r *http.Request, cfg trustedProxyConfig) string {
	if r == nil {
		return ""
	}
	peer := remoteAddrIP(r)
	if peer == nil {
		return ""
	}
	if !cfg.trusts(peer) {
		return peer.String()
	}
	headers := r.Header.Values("X-Forwarded-For")
	for i := len(headers) - 1; i >= 0; i-- {
		hops := strings.Split(headers[i], ",")
		for j := len(hops) - 1; j >= 0; j-- {
			ip := net.ParseIP(strings.TrimSpace(hops[j]))
			if ip == nil {
				// An invalid hop ends the chain. Values before it cannot be attributed.
				return peer.String()
			}
			if cfg.mode == "all" || !cfg.trusts(ip) {
				return ip.String()
			}
		}
	}
	return peer.String()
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
