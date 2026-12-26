package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"xdesk/server/internal/product"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/relay"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/store"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/webui"
)

// Version can be overridden at build time via -ldflags "-X main.Version=...".
var Version = product.Version

type Config struct {
	Addr                string
	DBPath              string
	JWTSecret           string
	PublicHost          string
	TURNPort            string
	TURNPublicPort      string
	TURNMinPort         uint16
	TURNMaxPort         uint16
	DisableEmbeddedTURN bool
	STUNURL             string
	TURNURL             string
	TURNUser            string
	TURNPass            string
}

type authRateLimiter struct {
	mu      sync.Mutex
	windows map[string][]time.Time
}

func newAuthRateLimiter() *authRateLimiter {
	return &authRateLimiter{windows: make(map[string][]time.Time)}
}

func (l *authRateLimiter) allow(key string, limit int, window time.Duration) bool {
	now := time.Now()
	cutoff := now.Add(-window)
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.windows) > 4096 {
		for k, ts := range l.windows {
			if len(ts) == 0 || ts[len(ts)-1].Before(cutoff) {
				delete(l.windows, k)
			}
		}
	}
	entries := l.windows[key]
	keep := entries[:0]
	for _, t := range entries {
		if t.After(cutoff) {
			keep = append(keep, t)
		}
	}
	if len(keep) >= limit {
		l.windows[key] = keep
		return false
	}
	l.windows[key] = append(keep, now)
	return true
}

type Server struct {
	releases       releaseCache
	cfg            Config
	store          *store.Store
	auth           *auth.Manager
	hub            *signaling.Hub
	relay          *relay.RelayServer
	relayHostMu    sync.Mutex
	wsRelay        *relay.WSRelay
	authLimiter    *authRateLimiter
	sharedTURNPort bool
	turnTLSURL     string
	handler        http.Handler
}

func NewServer(cfg Config, st *store.Store) *Server {
	if cfg.TURNMinPort == 0 || cfg.TURNMaxPort == 0 || cfg.TURNMaxPort < cfg.TURNMinPort {
		cfg.TURNMinPort = 49152
		cfg.TURNMaxPort = 49252
	}
	addrPort := extractPortOnly(cfg.Addr)
	if addrPort == "" {
		addrPort = "8080"
	}
	if strings.TrimSpace(cfg.TURNPort) == "" {
		cfg.TURNPort = addrPort
	}
	authMgr := auth.NewManager(cfg.JWTSecret, st)
	hub := signaling.NewHub(st, authMgr)
	wsRelay := relay.NewWSRelay(authMgr)
	wsRelay.ValidateForward = hub.ValidateForwardRelay
	wsRelay.AuthorizeDesktop = hub.AuthorizeDesktopRelay
	s := &Server{
		cfg:            cfg,
		store:          st,
		auth:           authMgr,
		hub:            hub,
		wsRelay:        wsRelay,
		authLimiter:    newAuthRateLimiter(),
		sharedTURNPort: cfg.TURNPort == addrPort,
	}
	s.handler = s.routes()
	return s
}

// SetRelay attaches the embedded TURN relay server so client-connected server hosts can update RelayAddress dynamically.
func (s *Server) SetRelay(r *relay.RelayServer) {
	s.relay = r
}

func (s *Server) refreshRelayHost() {
	if s.relay == nil {
		return
	}
	s.relayHostMu.Lock()
	defer s.relayHostMu.Unlock()
	if host := s.effectivePublicHost(); host != "" {
		s.relay.UpdateHost(host)
	} else {
		s.relay.ResetDynamicIP()
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	// Public endpoints
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)

	// WebSocket signaling & single-port media relay (token via Bearer or ?token=)
	mux.HandleFunc("GET /ws", s.hub.ServeWS)
	mux.HandleFunc("GET /ws/relay", s.wsRelay.ServeWS)

	// Authenticated endpoints
	authed := http.NewServeMux()
	authed.HandleFunc("GET /api/ice", s.handleICE)
	authed.HandleFunc("GET /api/auth/me", s.handleMe)
	authed.HandleFunc("POST /api/auth/ws-ticket", s.handleWSTicket)
	authed.HandleFunc("POST /api/auth/password", s.handleChangePassword)
	authed.HandleFunc("GET /api/auth/sessions", s.handleListSessions)
	authed.HandleFunc("DELETE /api/auth/sessions/{id}", s.handleDeleteSession)

	authed.HandleFunc("GET /api/account/sync", s.handleAccountSnapshot)
	authed.HandleFunc("PATCH /api/account/preferences", s.handleAccountPreferencePatch)
	authed.HandleFunc("PATCH /api/account/device-preferences/{deviceId}", s.handleAccountPreferencePatch)
	authed.HandleFunc("POST /api/account/port-forward-rules", s.handleForwardTemplate)
	authed.HandleFunc("PATCH /api/account/port-forward-rules/{id}", s.handleForwardTemplate)
	authed.HandleFunc("DELETE /api/account/port-forward-rules/{id}", s.handleForwardTemplate)
	authed.HandleFunc("POST /api/account/touch-layouts", s.handleTouchLayout)
	authed.HandleFunc("PATCH /api/account/touch-layouts/{id}", s.handleTouchLayout)
	authed.HandleFunc("DELETE /api/account/touch-layouts/{id}", s.handleTouchLayout)
	authed.HandleFunc("GET /api/account/update-channel", s.handleGetUpdatePolicies)
	authed.HandleFunc("PATCH /api/account/update-channel", s.handleSetDefaultUpdateChannel)
	authed.HandleFunc("PATCH /api/devices/{id}/update-channel", s.handleSetDeviceUpdatePolicy)
	authed.HandleFunc("POST /api/update-device/bind", s.handleBindUpdateDevice)
	authed.HandleFunc("POST /api/update-device/receipt", s.handleReportUpdatePolicy)
	authed.HandleFunc("POST /api/devices/{id}/update-task", s.handleCreateUpdateTask)
	authed.HandleFunc("GET /api/devices/{id}/update-task", s.handleGetUpdateTask)
	authed.HandleFunc("DELETE /api/devices/{id}/update-task/{task}", s.handleCancelUpdateTask)
	authed.HandleFunc("GET /api/update-device/task", s.handleGetUpdateTask)
	authed.HandleFunc("POST /api/update-device/task/{id}", s.handleReportUpdateTask)
	authed.HandleFunc("GET /api/devices", s.handleListDevices)
	authed.HandleFunc("POST /api/devices/register", s.handleRegisterDevice)
	authed.HandleFunc("PATCH /api/devices/{id}", s.handleUpdateDevice)
	authed.HandleFunc("DELETE /api/devices/{id}", s.handleDeleteDevice)
	authed.HandleFunc("POST /api/devices/{id}/wake", s.handleWakeDevice)
	authed.HandleFunc("POST /api/devices/{id}/command", s.handleDeviceCommand)
	authed.HandleFunc("GET /api/devices/{id}/preview", s.handleGetDevicePreview)
	authed.HandleFunc("POST /api/devices/{id}/preview", s.handleUploadDevicePreview)
	authed.HandleFunc("GET /api/audit-logs", s.handleListAuditLogs)

	authed.HandleFunc("GET /api/admin/settings", s.handleGetAdminSettings)
	authed.HandleFunc("PATCH /api/admin/settings", s.handlePatchAdminSettings)
	authed.HandleFunc("POST /api/admin/test-relay", s.handleAdminTestRelay)
	authed.HandleFunc("GET /api/admin/users", s.handleAdminListUsers)
	authed.HandleFunc("POST /api/admin/users", s.handleAdminCreateUser)
	authed.HandleFunc("POST /api/admin/users/{id}/password", s.handleAdminResetUserPassword)
	authed.HandleFunc("DELETE /api/admin/users/{id}", s.handleAdminDeleteUser)

	mux.Handle("/api/", s.auth.Middleware(authed))

	// Embedded Web Client SPA
	mux.Handle("/", webui.Handler())

	return withCORS(mux)
}

func (s *Server) embeddedTURNCredentials() (string, string) {
	secret, _ := s.store.GetSetting("embedded_turn_secret", "")
	if secret == "" {
		secret = auth.RandomID("turn")
		_ = s.store.SetSetting("embedded_turn_secret", secret)
	}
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

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	regOpen, _ := s.store.GetSetting("registration_open", "true")
	users, _ := s.store.CountUsers()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":            "ok",
		"version":           Version,
		"initialized":       users > 0,
		"registration_open": regOpen == "true",
		"timestamp":         time.Now().UnixMilli(),
	})
}

// A dedicated TLS listener can be mapped to TCP 443 on a separate address.
func optionalTURNTLSListener(certFile, keyFile, publicHost, address string) (net.Listener, string, error) {
	if certFile == "" && keyFile == "" {
		return nil, "", nil
	}
	host, _ := splitHostPortLoose(publicHost)
	if certFile == "" || keyFile == "" || host == "" {
		return nil, "", fmt.Errorf("certificate, key and public host are required")
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, "", err
	}
	if err := cert.Leaf.VerifyHostname(host); err != nil {
		return nil, "", err
	}
	listener, err := tls.Listen("tcp", address, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		return nil, "", err
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	return listener, "turns:" + net.JoinHostPort(host, port) + "?transport=tcp", nil
}

func (s *Server) handleICE(w http.ResponseWriter, r *http.Request) {
	stunURL, turnURL, turnUser, turnPass := s.resolveEffectiveICE(r, s.effectiveICEConfig())

	iceServers := make([]map[string]any, 0, 3)
	if stunURL != "" {
		iceServers = append(iceServers, map[string]any{"urls": stunURL})
	}
	if turnURL != "" {
		turn := map[string]any{"urls": turnURL}
		if turnUser != "" {
			turn["username"] = turnUser
			turn["credential"] = turnPass
		}
		iceServers = append(iceServers, turn)
	}
	if !s.cfg.DisableEmbeddedTURN && s.turnTLSURL != "" {
		if username, password := s.issueEmbeddedTURNCredentials(r); username != "" {
			iceServers = append(iceServers, map[string]any{"urls": s.turnTLSURL, "username": username, "credential": password})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ice_servers": iceServers,
	})
}

func (s *Server) issueEmbeddedTURNCredentials(r *http.Request) (string, string) {
	claims, ok := auth.FromContext(r.Context())
	if !ok {
		return "", ""
	}
	expires := time.Unix(claims.ExpiresAt, 0)
	if limit := time.Now().Add(12 * time.Hour); expires.After(limit) {
		expires = limit
	}
	baseUser, secret := s.embeddedTURNCredentials()
	return relay.IssueTempCredentials(baseUser, secret, claims.SessionID, expires)
}

func (s *Server) validTURNSession(sessionID string) bool {
	_, err := s.store.GetSession(sessionID)
	return err == nil
}

func allowCORSOrigin(r *http.Request, origin string) bool {
	return stream.AllowOrigin(r, origin)
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		origin := r.Header.Get("Origin")
		if origin != "" && allowCORSOrigin(r, origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

const maxJSONBodyBytes = 1 << 20 // 1 MiB

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	return json.NewDecoder(r.Body).Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeErr(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envUint16(key string, fallback uint16) uint16 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseUint(v, 10, 16)
	if err != nil || n == 0 {
		return fallback
	}
	return uint16(n)
}

func main() {
	addr := envOr("XDESK_ADDR", ":8080")
	if len(os.Args) == 2 && os.Args[1] == "-healthcheck" {
		if err := checkWebHealth(addr); err != nil {
			log.Fatal(err)
		}
		return
	}
	web, err := loadWebTLS()
	if err != nil {
		log.Fatalf("configure web TLS: %v", err)
	}
	defaultTURNPort := extractPortOnly(addr)
	if defaultTURNPort == "" {
		defaultTURNPort = "8080"
	}
	jwtSecret := envOr("XDESK_JWT_SECRET", "")
	cfg := Config{
		Addr:                addr,
		DBPath:              webDBPath(),
		JWTSecret:           jwtSecret,
		PublicHost:          envOr("XDESK_PUBLIC_HOST", ""),
		TURNPort:            envOr("XDESK_TURN_PORT", defaultTURNPort),
		TURNPublicPort:      envOr("XDESK_TURN_PUBLIC_PORT", ""),
		TURNMinPort:         envUint16("XDESK_TURN_MIN_PORT", 49152),
		TURNMaxPort:         envUint16("XDESK_TURN_MAX_PORT", 49252),
		DisableEmbeddedTURN: envOr("XDESK_DISABLE_TURN", "") == "true",
		STUNURL:             envOr("XDESK_STUN_URL", ""),
		TURNURL:             envOr("XDESK_TURN_URL", ""),
		TURNUser:            envOr("XDESK_TURN_USER", ""),
		TURNPass:            envOr("XDESK_TURN_PASS", ""),
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open store failed: %v", err)
	}
	defer st.Close()

	if cfg.JWTSecret == "" {
		persisted, _ := st.GetSetting("jwt_secret", "")
		if persisted == "" {
			buf := make([]byte, 32)
			if _, err := rand.Read(buf); err != nil {
				log.Fatalf("generate jwt secret failed: %v", err)
			}
			persisted = hex.EncodeToString(buf)
			if err := st.SetSetting("jwt_secret", persisted); err != nil {
				log.Fatalf("persist jwt secret failed: %v", err)
			}
			log.Printf("[auth] generated and persisted random jwt_secret in SQLite (set XDESK_JWT_SECRET to override)")
		}
		cfg.JWTSecret = persisted
	}

	srv := NewServer(cfg, st)
	raw, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		log.Fatalf("listen %s: %v", cfg.Addr, err)
	}

	if !cfg.DisableEmbeddedTURN {
		var listeners []net.Listener
		tlsListener, tlsURL, err := optionalTURNTLSListener(
			os.Getenv("XDESK_TURN_TLS_CERT"), os.Getenv("XDESK_TURN_TLS_KEY"),
			envOr("XDESK_TURN_TLS_HOST", srv.effectivePublicHost()), envOr("XDESK_TURN_TLS_ADDR", ":443"),
		)
		if err != nil {
			log.Printf("[turn] TLS listener disabled: %v", err)
		} else if tlsListener != nil {
			listeners = append(listeners, tlsListener)
		}
		turnSrv, err := relay.Start(":"+srv.cfg.TURNPort, "", "xdesk.local", cfg.TURNMinPort, cfg.TURNMaxPort,
			srv.embeddedTURNCredentials, srv.validTURNSession, listeners...)
		if err != nil {
			if tlsListener != nil {
				_ = tlsListener.Close()
			}
			srv.cfg.DisableEmbeddedTURN = true
			log.Printf("[turn] embedded STUN/TURN skipped: %v", err)
		} else {
			srv.SetRelay(turnSrv)
			srv.turnTLSURL = tlsURL
			if tlsListener != nil {
				log.Printf("[turn] TLS listener active on %s", tlsListener.Addr())
			}
			srv.refreshRelayHost()
			defer turnSrv.Close()
		}
	}

	sigCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	// Periodically prune expired sessions (>30d inactive) and old audit logs (>90d or >50k rows).
	go func() {
		const (
			sessionMaxAgeSec = 30 * 24 * 3600
			auditMaxAgeSec   = 90 * 24 * 3600
			auditMaxRows     = 50000
		)
		runPrune := func() {
			sessions, err := st.PruneExpiredSessions(sessionMaxAgeSec)
			for _, session := range sessions {
				srv.hub.DisconnectSession(session.UserID, session.ID)
				srv.wsRelay.DisconnectSession(session.UserID, session.ID)
			}
			if err != nil {
				log.Printf("[maintenance] prune expired sessions: %v", err)
			} else if len(sessions) > 0 {
				log.Printf("[maintenance] pruned %d expired sessions", len(sessions))
			}
			if n, err := st.PruneAuditLogs(auditMaxAgeSec, auditMaxRows); err == nil && n > 0 {
				log.Printf("[maintenance] pruned %d old audit log entries", n)
			}
		}
		runPrune()
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-sigCtx.Done():
				return
			case <-ticker.C:
				runPrune()
			}
		}
	}()

	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	if web.automatic {
		web.logSelfSigned()
	}
	go web.watch(sigCtx)
	listener, protocols := web.listener(raw)
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-sigCtx.Done()
		log.Printf("shutting down xdesk-server gracefully...")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutCtx); err != nil {
			log.Printf("graceful shutdown: %v", err)
		}
	}()

	log.Printf("xdesk-server %s listening on %s (%s, db=%s)", Version, listener.Addr(), protocols, cfg.DBPath)
	if err := httpSrv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server error: %v", err)
	}
	<-shutdownDone
}
