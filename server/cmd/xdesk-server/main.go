package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	InstallerDir        string
	SetupDigest         *[32]byte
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

type Server struct {
	installers     installerStore
	releases       releaseCache
	cfg            Config
	store          *store.Store
	auth           *auth.Manager
	hub            *signaling.Hub
	relay          *relay.RelayServer
	relayHostMu    sync.Mutex
	turnSecret     atomic.Pointer[string]
	wsRelay        *relay.WSRelay
	authLimiter    *authRateLimiter
	loginAccounts  *authRateLimiter
	setupDigest    atomic.Pointer[[32]byte]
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
		loginAccounts:  newAuthRateLimiter(),
		sharedTURNPort: cfg.TURNPort == addrPort,
	}
	s.installers = newInstallerStore(cfg.InstallerDir, Version)
	s.setupDigest.Store(cfg.SetupDigest)
	s.cfg.SetupDigest = nil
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
	mux.HandleFunc("GET /api/installers", s.handleInstallers)
	mux.HandleFunc("GET /api/installers/{version}/{name}", s.handleInstallerDownload)
	mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)

	// WebSocket signaling & single-port media relay (token via Bearer or ?token=)
	mux.HandleFunc("GET /ws", s.hub.ServeWS)
	mux.HandleFunc("GET /ws/relay", s.wsRelay.ServeWS)

	// Authenticated endpoints
	authed := http.NewServeMux()
	authed.HandleFunc("GET /api/ice", s.handleICE)
	authed.HandleFunc("GET /api/releases/{channel}", s.handleReleaseCatalog)
	authed.HandleFunc("GET /api/auth/totp", s.handleFactor)
	authed.HandleFunc("POST /api/auth/totp", s.handleFactor)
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
	authed.HandleFunc("POST /api/devices/{id}/assistance", s.handleAssistance)
	authed.HandleFunc("DELETE /api/devices/{id}/assistance", s.handleAssistance)
	authed.HandleFunc("POST /api/devices/{id}/host-credential", s.handleHostCredential)
	authed.HandleFunc("POST /api/devices/{id}/account-pairing", s.handleAccountPairing)
	authed.HandleFunc("DELETE /api/devices/{id}/host-credential", s.handleRevokeHostCredential)
	authed.HandleFunc("PATCH /api/devices/{id}", s.handleUpdateDevice)
	authed.HandleFunc("DELETE /api/devices/{id}", s.handleDeleteDevice)
	authed.HandleFunc("POST /api/devices/{id}/wake", s.handleWakeDevice)
	authed.HandleFunc("POST /api/devices/{id}/command", s.handleDeviceCommand)
	authed.HandleFunc("GET /api/devices/{id}/preview", s.handleGetDevicePreview)
	authed.HandleFunc("POST /api/devices/{id}/preview", s.handleUploadDevicePreview)
	authed.HandleFunc("GET /api/audit-logs", s.handleListAuditLogs)

	authed.HandleFunc("GET /api/admin/settings", s.handleGetAdminSettings)
	authed.HandleFunc("GET /api/admin/upgrade-check", s.handleUpgradeCheck)
	authed.HandleFunc("PATCH /api/admin/settings", s.handlePatchAdminSettings)
	authed.HandleFunc("POST /api/admin/test-relay", s.handleAdminTestRelay)
	authed.HandleFunc("GET /api/admin/users", s.handleAdminListUsers)
	authed.HandleFunc("POST /api/admin/users", s.handleAdminCreateUser)
	authed.HandleFunc("POST /api/admin/users/{id}/password", s.handleAdminResetUserPassword)
	authed.HandleFunc("DELETE /api/admin/users/{id}", s.handleAdminDeleteUser)

	mux.Handle("/api/", s.hostCredentialGateway(s.auth.Middleware(authed)))

	// Embedded Web Client SPA
	mux.Handle("/", webui.Handler())

	return withCORS(mux)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	regOpen, _ := s.store.GetSetting("registration_open", "false")
	writeJSON(w, http.StatusOK, map[string]any{
		"status":            "ok",
		"version":           Version,
		"revision":          sourceRevision(),
		"build_sha256":      buildDigest(),
		"schema_version":    store.SchemaVersion(),
		"registration_open": regOpen == "true",
		"timestamp":         time.Now().UnixMilli(),
	})
}

// A dedicated TLS listener can be mapped to TCP 443 on a separate address.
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
	if len(os.Args) > 1 && os.Args[1] == "--check-upgrade" {
		os.Exit(inspectUpgrade(os.Args[1:], os.Stdout, os.Stderr))
	}
	if len(os.Args) == 2 && (os.Args[1] == "-version" || os.Args[1] == "--version") {
		fmt.Println(buildDescription())
		return
	}
	addr := envOr("XDESK_ADDR", ":8080")
	if len(os.Args) == 2 && os.Args[1] == "-healthcheck" {
		if err := checkWebHealth(addr); err != nil {
			log.Fatal(err)
		}
		return
	}
	log.Print(buildDescription())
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
		InstallerDir:        envOr("XDESK_INSTALLERS_DIR", ""),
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

	cfg.SetupDigest, err = prepareSetupToken(st, os.Getenv("XDESK_SETUP_TOKEN"), log.Printf)
	_ = os.Unsetenv("XDESK_SETUP_TOKEN")
	if err != nil {
		log.Fatalf("configure initial administrator: %v", err)
	}
	srv := NewServer(cfg, st)
	cfg.SetupDigest = nil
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

	go srv.runMaintenance(sigCtx)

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
