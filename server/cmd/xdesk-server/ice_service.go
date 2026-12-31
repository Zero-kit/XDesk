package main

import (
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/stream"
)

func (s *Server) embeddedTURNCredentials() (string, string) {
	if secret := s.turnSecret.Load(); secret != nil {
		return "xdesk", *secret
	}
	secret, err := s.store.GetSetting("embedded_turn_secret", "")
	if err != nil {
		return "", ""
	}
	if secret == "" {
		secret, err = s.store.EnsureSetting("embedded_turn_secret", auth.RandomID("turn"))
		if err != nil || secret == "" {
			return "", ""
		}
	}
	s.turnSecret.Store(&secret)
	return "xdesk", secret
}

func settingOrDefault(value, envFallback string) string {
	if v := strings.TrimSpace(value); v != "" {
		return v
	}
	return strings.TrimSpace(envFallback)
}

type iceConfig struct {
	stunURL, turnURL, turnUser, turnPass string
	publicHost, publicPort               string
}

func (s *Server) effectiveICEConfig() iceConfig {
	v, _ := s.store.NetworkSettings()
	return iceConfig{
		stunURL:    settingOrDefault(v["stun_url"], s.cfg.STUNURL),
		turnURL:    settingOrDefault(v["turn_url"], s.cfg.TURNURL),
		turnUser:   settingOrDefault(v["turn_user"], s.cfg.TURNUser),
		turnPass:   settingOrDefault(v["turn_pass"], s.cfg.TURNPass),
		publicHost: settingOrDefault(v["public_host"], s.cfg.PublicHost),
		publicPort: settingOrDefault(v["turn_public_port"], s.cfg.TURNPublicPort),
	}
}

func (s *Server) effectivePublicHost() string {
	host, _ := s.store.GetSetting("public_host", "")
	return settingOrDefault(host, s.cfg.PublicHost)
}

func (s *Server) effectiveTURNPublicPort() string {
	port, _ := s.store.GetSetting("turn_public_port", "")
	return settingOrDefault(port, s.cfg.TURNPublicPort)
}

func normalizeSettingValue(submitted, envDefault string) string {
	v := strings.TrimSpace(submitted)
	if v == strings.TrimSpace(envDefault) {
		return ""
	}
	return v
}

func sanitizePublicHost(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if strings.Contains(v, "://") {
		if u, err := url.Parse(v); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	if i := strings.IndexByte(v, '/'); i >= 0 {
		v = v[:i]
	}
	h, _ := splitHostPortLoose(v)
	return strings.TrimSpace(h)
}

func isLoopbackOrLocalHost(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if h == "" || h == "localhost" || h == "0.0.0.0" || h == "::" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return true
	}
	return false
}

func extractPortOnly(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if _, p, err := net.SplitHostPort(addr); err == nil && p != "" {
		return p
	}
	return ""
}

func splitHostPortLoose(hostport string) (string, string) {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return "", ""
	}
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		return strings.Trim(h, "[]"), strings.TrimSpace(p)
	}
	return strings.Trim(hostport, "[]"), ""
}

func requestHostPort(r *http.Request, publicHost string) (string, string) {
	if h, p := splitHostPortLoose(publicHost); h != "" {
		return h, p
	}
	if r != nil {
		if fwd := stream.ForwardedHost(r); fwd != "" {
			if h, p := splitHostPortLoose(fwd); h != "" {
				return h, p
			}
		}
		if h, p := splitHostPortLoose(r.Host); h != "" {
			return h, p
		}
	}
	return "127.0.0.1", ""
}

func (s *Server) resolveEffectiveICE(r *http.Request, cfg iceConfig) (stunURL, turnURL, turnUser, turnPass string) {
	stunURL, turnURL, turnUser, turnPass = cfg.stunURL, cfg.turnURL, cfg.turnUser, cfg.turnPass
	host, reqPort := requestHostPort(r, cfg.publicHost)
	effectivePort := cfg.publicPort
	if effectivePort == "" {
		if s.sharedTURNPort && reqPort != "" {
			effectivePort = reqPort
		} else {
			effectivePort = s.cfg.TURNPort
			if effectivePort == "" {
				effectivePort = "8080"
			}
		}
	}

	if !s.cfg.DisableEmbeddedTURN && stunURL == "" {
		stunURL = "stun:" + net.JoinHostPort(host, effectivePort)
	}
	if !s.cfg.DisableEmbeddedTURN && turnURL == "" {
		turnURL = "turn:" + net.JoinHostPort(host, effectivePort)
		turnUser, turnPass = s.issueEmbeddedTURNCredentials(r)
		// Only update the global TURN relay IP from trusted server-side configuration
		// (env var or admin-saved DB setting), never from unvalidated request headers.
		if cfg.publicHost != "" {
			s.refreshRelayHost()
		}
	}
	return stunURL, turnURL, turnUser, turnPass
}

func (s *Server) autoDetectNetworkOnFirstAdmin(r *http.Request) {
	reqHost, reqPort := requestHostPort(r, "")
	if isLoopbackOrLocalHost(reqHost) {
		return
	}
	if s.effectivePublicHost() == "" {
		if err := s.store.SetSetting("public_host", reqHost); err == nil {
			log.Printf("[setup] auto-detected public_host=%s on first admin registration", reqHost)
			s.refreshRelayHost()
		}
	}
	if s.effectiveTURNPublicPort() == "" && reqPort != "" && reqPort != "80" && reqPort != "443" && reqPort != s.cfg.TURNPort {
		if p, err := strconv.ParseUint(reqPort, 10, 16); err == nil && p > 0 {
			portStr := strconv.FormatUint(p, 10)
			if err := s.store.SetSetting("turn_public_port", portStr); err == nil {
				log.Printf("[setup] auto-detected turn_public_port=%s on first admin registration", portStr)
			}
		}
	}
}
