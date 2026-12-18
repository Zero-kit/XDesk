package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/relay"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/store"
	"xdesk/server/internal/webui"
)

type Config struct {
	Addr                string
	DBPath              string
	JWTSecret           string
	PublicHost          string
	PublicIP            string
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
	cfg            Config
	store          *store.Store
	auth           *auth.Manager
	hub            *signaling.Hub
	relay          *relay.RelayServer
	wsRelay        *relay.WSRelay
	authLimiter    *authRateLimiter
	sharedTURNPort bool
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
	authed.HandleFunc("POST /api/auth/password", s.handleChangePassword)
	authed.HandleFunc("GET /api/auth/sessions", s.handleListSessions)
	authed.HandleFunc("DELETE /api/auth/sessions/{id}", s.handleDeleteSession)

	authed.HandleFunc("GET /api/devices", s.handleListDevices)
	authed.HandleFunc("POST /api/devices/register", s.handleRegisterDevice)
	authed.HandleFunc("PATCH /api/devices/{id}", s.handleUpdateDevice)
	authed.HandleFunc("DELETE /api/devices/{id}", s.handleDeleteDevice)

	authed.HandleFunc("GET /api/admin/settings", s.handleGetAdminSettings)
	authed.HandleFunc("PATCH /api/admin/settings", s.handlePatchAdminSettings)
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

func (s *Server) effectiveICEConfig() (stunURL, turnURL, turnUser, turnPass string) {
	stunURL, _ = s.store.GetSetting("stun_url", s.cfg.STUNURL)
	turnURL, _ = s.store.GetSetting("turn_url", s.cfg.TURNURL)
	turnUser, _ = s.store.GetSetting("turn_user", s.cfg.TURNUser)
	turnPass, _ = s.store.GetSetting("turn_pass", s.cfg.TURNPass)
	return
}

func (s *Server) effectiveTURNPublicPort() string {
	v, _ := s.store.GetSetting("turn_public_port", s.cfg.TURNPublicPort)
	return strings.TrimSpace(v)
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
		if xfh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); xfh != "" {
			first := strings.TrimSpace(strings.Split(xfh, ",")[0])
			if h, p := splitHostPortLoose(first); h != "" {
				return h, p
			}
		}
		if h, p := splitHostPortLoose(r.Host); h != "" {
			return h, p
		}
	}
	return "127.0.0.1", ""
}

func (s *Server) resolveEffectiveICE(r *http.Request) (stunURL, turnURL, turnUser, turnPass, host, effectivePort string) {
	stunURL, turnURL, turnUser, turnPass = s.effectiveICEConfig()

	host, reqPort := requestHostPort(r, s.cfg.PublicHost)
	if pubPort := s.effectiveTURNPublicPort(); pubPort != "" {
		effectivePort = pubPort
	} else if s.sharedTURNPort && reqPort != "" {
		effectivePort = reqPort
	} else {
		effectivePort = s.cfg.TURNPort
		if effectivePort == "" {
			effectivePort = "8080"
		}
	}

	if stunURL == "" {
		stunURL = "stun:" + net.JoinHostPort(host, effectivePort)
	}
	if turnURL == "" {
		turnURL = "turn:" + net.JoinHostPort(host, effectivePort)
		// Built-in embedded TURN always uses auto-generated credentials stored in SQLite.
		turnUser, turnPass = s.embeddedTURNCredentials()
		// Only update the global TURN relay IP from trusted server-side configuration,
		// never from unvalidated client Host / X-Forwarded-Host headers.
		if s.relay != nil && strings.TrimSpace(s.cfg.PublicHost) != "" {
			s.relay.UpdateHost(host)
		}
	}
	return stunURL, turnURL, turnUser, turnPass, host, effectivePort
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	regOpen, _ := s.store.GetSetting("registration_open", "true")
	writeJSON(w, http.StatusOK, map[string]any{
		"status":            "ok",
		"version":           "0.2.22",
		"registration_open": regOpen == "true",
		"timestamp":         time.Now().UnixMilli(),
	})
}

func (s *Server) handleICE(w http.ResponseWriter, r *http.Request) {
	stunURL, turnURL, turnUser, turnPass, _, _ := s.resolveEffectiveICE(r)

	iceServers := make([]map[string]any, 0, 5)
	iceServers = append(iceServers, map[string]any{"urls": stunURL})
	turn := map[string]any{"urls": turnURL}
	if turnUser != "" {
		turn["username"] = turnUser
		turn["credential"] = turnPass
	}
	iceServers = append(iceServers, turn)

	// Append public STUN fallbacks so P2P hole-punching still works when deployed behind TCP-only frp.
	for _, pubSTUN := range []string{
		"stun:stun.miwifi.com:3478",
		"stun:stun.qq.com:3478",
		"stun:stun.cloudflare.com:3478",
	} {
		if pubSTUN != stunURL {
			iceServers = append(iceServers, map[string]any{"urls": pubSTUN})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ice_servers": iceServers,
	})
}

type authRequest struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	DeviceName string `json:"device_name"`
	ClientInfo string `json:"client_info"`
}

func clientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if first != "" {
			return first
		}
	}
	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.authLimiter.allow("reg:"+clientIP(r), 10, time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "too_many_requests")
		return
	}
	var req authRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	req.Username = strings.TrimSpace(strings.ToLower(req.Username))
	if len(req.Username) < 2 || len(req.Password) < 6 {
		writeErr(w, http.StatusBadRequest, "invalid_username_or_password_min_6")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hash_error")
		return
	}

	user, err := s.store.RegisterUser(store.User{
		ID:           auth.RandomID("usr"),
		Username:     req.Username,
		PasswordHash: hash,
		CreatedAt:    time.Now().Unix(),
	})
	if err != nil {
		if errors.Is(err, store.ErrForbidden) {
			writeErr(w, http.StatusForbidden, "registration_closed")
			return
		}
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "username_already_exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}

	s.issueSessionResponse(w, r, user, req.DeviceName, req.ClientInfo)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.authLimiter.allow("login:"+clientIP(r), 20, time.Minute) {
		writeErr(w, http.StatusTooManyRequests, "too_many_requests")
		return
	}
	var req authRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	user, err := s.store.GetUserByUsername(req.Username)
	if err != nil || !auth.VerifyPassword(user.PasswordHash, req.Password) {
		writeErr(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	s.issueSessionResponse(w, r, user, req.DeviceName, req.ClientInfo)
}

func (s *Server) issueSessionResponse(w http.ResponseWriter, r *http.Request, user store.User, deviceName, clientInfo string) {
	sessID := auth.RandomID("ses")
	token, err := s.auth.SignToken(auth.Claims{
		UserID:    user.ID,
		SessionID: sessID,
		Username:  user.Username,
		IsAdmin:   user.IsAdmin,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token_error")
		return
	}
	if deviceName == "" {
		deviceName = "Web 控制端"
	}
	ua := strings.TrimSpace(clientInfo)
	if ua == "" {
		ua = r.UserAgent()
	}
	now := time.Now().Unix()
	_ = s.store.CreateSession(store.Session{
		ID:         sessID,
		UserID:     user.ID,
		TokenHash:  auth.HashToken(token),
		DeviceName: deviceName,
		UserAgent:  ua,
		CreatedAt:  now,
		LastSeenAt: now,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"token":      token,
		"session_id": sessID,
		"user":       user,
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	user, err := s.store.GetUserByID(claims.UserID)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "user_not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       user,
		"session_id": claims.SessionID,
	})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	if len(req.NewPassword) < 6 {
		writeErr(w, http.StatusBadRequest, "password_min_6")
		return
	}
	user, err := s.store.GetUserByID(claims.UserID)
	if err != nil || !auth.VerifyPassword(user.PasswordHash, req.CurrentPassword) {
		writeErr(w, http.StatusUnauthorized, "invalid_current_password")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hash_error")
		return
	}
	if err := s.store.UpdateUserPassword(claims.UserID, hash); err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	// Revoke all other active sessions and disconnect their signaling sockets.
	_ = s.store.DeleteUserSessions(claims.UserID, claims.SessionID)
	s.hub.DisconnectUser(claims.UserID, claims.SessionID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	sessions, err := s.store.ListSessions(claims.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions":           sessions,
		"current_session_id": claims.SessionID,
	})
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	id := r.PathValue("id")
	if err := s.store.DeleteSession(claims.UserID, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "session_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	s.hub.DisconnectSession(claims.UserID, id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	devices, err := s.store.ListDevices(claims.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	for i := range devices {
		devices[i].Online = s.hub.IsHostOnline(claims.UserID, devices[i].ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (s *Server) handleRegisterDevice(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	var req struct {
		ID                 string `json:"id"`
		Name               string `json:"name"`
		OS                 string `json:"os"`
		GPU                string `json:"gpu"`
		Resolution         string `json:"resolution"`
		RefreshRate        int    `json:"refresh_rate"`
		Codecs             string `json:"codecs"`
		AllowRemoteControl *bool  `json:"allow_remote_control"`
		MACAddress         string `json:"mac_address"`
		LANIP              string `json:"lan_ip"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		req.ID = auth.RandomID("dev")
	}
	if strings.TrimSpace(req.Name) == "" {
		req.Name = "未命名设备"
	}
	devID := strings.TrimSpace(req.ID)
	allow := true
	if req.AllowRemoteControl != nil {
		allow = *req.AllowRemoteControl
	} else if existing, gerr := s.store.GetDevice(claims.UserID, devID); gerr == nil {
		// Preserve existing remote-control preference when caller omits the field.
		allow = existing.AllowRemoteControl
	}
	lanIP := strings.TrimSpace(req.LANIP)
	if net.ParseIP(lanIP) == nil {
		lanIP = ""
	}
	dev, err := s.store.UpsertDevice(store.Device{
		ID:                 devID,
		UserID:             claims.UserID,
		Name:               strings.TrimSpace(req.Name),
		OS:                 req.OS,
		GPU:                req.GPU,
		Resolution:         req.Resolution,
		RefreshRate:        req.RefreshRate,
		Codecs:             req.Codecs,
		AllowRemoteControl: allow,
		MACAddress:         req.MACAddress,
		LANIP:              lanIP,
	})
	if err != nil {
		if errors.Is(err, store.ErrForbidden) {
			writeErr(w, http.StatusForbidden, "device_owned_by_another_account")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	dev.Online = s.hub.IsHostOnline(claims.UserID, dev.ID)
	s.hub.BroadcastDeviceUpdate(claims.UserID, dev.ID)
	writeJSON(w, http.StatusOK, map[string]any{"device": dev})
}

func (s *Server) handleUpdateDevice(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	deviceID := r.PathValue("id")
	var req struct {
		Name               *string `json:"name"`
		AllowRemoteControl *bool   `json:"allow_remote_control"`
		Resolution         *string `json:"resolution"`
		RefreshRate        *int    `json:"refresh_rate"`
		GPU                *string `json:"gpu"`
		Codecs             *string `json:"codecs"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	dev, err := s.store.UpdateDevice(claims.UserID, deviceID, store.DevicePatch{
		Name:               req.Name,
		AllowRemoteControl: req.AllowRemoteControl,
		Resolution:         req.Resolution,
		RefreshRate:        req.RefreshRate,
		GPU:                req.GPU,
		Codecs:             req.Codecs,
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "device_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	dev.Online = s.hub.IsHostOnline(claims.UserID, dev.ID)
	s.hub.BroadcastDeviceUpdate(claims.UserID, dev.ID)
	writeJSON(w, http.StatusOK, map[string]any{"device": dev})
}

func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	deviceID := r.PathValue("id")
	if err := s.store.DeleteDevice(claims.UserID, deviceID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "device_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetAdminSettings(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	if !claims.IsAdmin {
		writeErr(w, http.StatusForbidden, "admin_required")
		return
	}
	regOpen, _ := s.store.GetSetting("registration_open", "true")
	stunURL, turnURL, turnUser, turnPass := s.effectiveICEConfig()
	turnPublicPort := s.effectiveTURNPublicPort()
	effSTUN, effTURN, _, _, _, _ := s.resolveEffectiveICE(r)
	users, _ := s.store.CountUsers()
	hosts, ctrls := s.hub.Stats()

	relayIP := ""
	minP, maxP := s.cfg.TURNMinPort, s.cfg.TURNMaxPort
	if s.relay != nil {
		relayIP = s.relay.CurrentRelayIP()
		minP, maxP = s.relay.PortRange()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"registration_open":  regOpen == "true",
		"total_users":        users,
		"online_hosts":       hosts,
		"online_controllers": ctrls,
		"stun_url":           stunURL,
		"turn_url":           turnURL,
		"turn_user":          turnUser,
		"turn_pass":          turnPass,
		"turn_public_port":   turnPublicPort,
		"effective_stun_url": effSTUN,
		"effective_turn_url": effTURN,
		"turn_port":          s.cfg.TURNPort,
		"relay_ip":           relayIP,
		"turn_port_range":    fmt.Sprintf("%d-%d", minP, maxP),
	})
}

func (s *Server) handlePatchAdminSettings(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	if !claims.IsAdmin {
		writeErr(w, http.StatusForbidden, "admin_required")
		return
	}
	var req struct {
		RegistrationOpen *bool   `json:"registration_open"`
		STUNURL          *string `json:"stun_url"`
		TURNURL          *string `json:"turn_url"`
		TURNUser         *string `json:"turn_user"`
		TURNPass         *string `json:"turn_pass"`
		TURNPublicPort   *string `json:"turn_public_port"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	if req.RegistrationOpen != nil {
		val := "false"
		if *req.RegistrationOpen {
			val = "true"
		}
		if err := s.store.SetSetting("registration_open", val); err != nil {
			writeErr(w, http.StatusInternalServerError, "db_error")
			return
		}
	}
	if req.TURNPublicPort != nil {
		portStr := strings.TrimSpace(*req.TURNPublicPort)
		if portStr != "" {
			p, err := strconv.ParseUint(portStr, 10, 16)
			if err != nil || p == 0 {
				writeErr(w, http.StatusBadRequest, "invalid_turn_public_port")
				return
			}
			portStr = strconv.FormatUint(p, 10)
		}
		if err := s.store.SetSetting("turn_public_port", portStr); err != nil {
			writeErr(w, http.StatusInternalServerError, "db_error")
			return
		}
	}
	for _, pair := range []struct {
		key string
		val *string
	}{
		{"stun_url", req.STUNURL},
		{"turn_url", req.TURNURL},
		{"turn_user", req.TURNUser},
		{"turn_pass", req.TURNPass},
	} {
		if pair.val != nil {
			if err := s.store.SetSetting(pair.key, strings.TrimSpace(*pair.val)); err != nil {
				writeErr(w, http.StatusInternalServerError, "db_error")
				return
			}
		}
	}
	s.handleGetAdminSettings(w, r)
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	if !claims.IsAdmin {
		writeErr(w, http.StatusForbidden, "admin_required")
		return
	}
	users, err := s.store.ListUsers()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	if !claims.IsAdmin {
		writeErr(w, http.StatusForbidden, "admin_required")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		IsAdmin  bool   `json:"is_admin"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	req.Username = strings.TrimSpace(strings.ToLower(req.Username))
	if len(req.Username) < 2 || len(req.Password) < 6 {
		writeErr(w, http.StatusBadRequest, "invalid_username_or_password_min_6")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hash_error")
		return
	}
	user := store.User{
		ID:           auth.RandomID("usr"),
		Username:     req.Username,
		PasswordHash: hash,
		IsAdmin:      req.IsAdmin,
		CreatedAt:    time.Now().Unix(),
	}
	if err := s.store.CreateUser(user); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "username_already_exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (s *Server) handleAdminResetUserPassword(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	if !claims.IsAdmin {
		writeErr(w, http.StatusForbidden, "admin_required")
		return
	}
	targetID := r.PathValue("id")
	var req struct {
		NewPassword string `json:"new_password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	if len(req.NewPassword) < 6 {
		writeErr(w, http.StatusBadRequest, "password_min_6")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hash_error")
		return
	}
	if err := s.store.UpdateUserPassword(targetID, hash); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "user_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	_ = s.store.DeleteUserSessions(targetID, "")
	s.hub.DisconnectUser(targetID, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	if !claims.IsAdmin {
		writeErr(w, http.StatusForbidden, "admin_required")
		return
	}
	targetID := r.PathValue("id")
	if targetID == claims.UserID {
		writeErr(w, http.StatusBadRequest, "cannot_delete_self")
		return
	}
	if err := s.store.DeleteUser(targetID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "user_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	s.hub.DisconnectUser(targetID, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func allowCORSOrigin(r *http.Request, origin string) bool {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "tauri" || host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "tauri.localhost" {
		return true
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwd != "" {
		first := strings.TrimSpace(strings.Split(fwd, ",")[0])
		if strings.EqualFold(u.Host, first) {
			return true
		}
	}
	return false
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	defaultTURNPort := extractPortOnly(addr)
	if defaultTURNPort == "" {
		defaultTURNPort = "8080"
	}
	jwtSecret := envOr("XDESK_JWT_SECRET", "")
	cfg := Config{
		Addr:                addr,
		DBPath:              envOr("XDESK_DB_PATH", "./data/xdesk.db"),
		JWTSecret:           jwtSecret,
		PublicHost:          envOr("XDESK_PUBLIC_HOST", ""),
		PublicIP:            envOr("XDESK_PUBLIC_IP", ""),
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

	if !cfg.DisableEmbeddedTURN {
		turnSrv, err := relay.Start(":"+srv.cfg.TURNPort, cfg.PublicIP, "xdesk.local", cfg.TURNMinPort, cfg.TURNMaxPort, func() (string, string) {
			return srv.embeddedTURNCredentials()
		})
		if err != nil {
			log.Printf("[turn] embedded STUN/TURN skipped: %v", err)
		} else {
			srv.SetRelay(turnSrv)
			if strings.TrimSpace(cfg.PublicHost) != "" {
				turnSrv.UpdateHost(cfg.PublicHost)
			}
			defer turnSrv.Close()
		}
	}

	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	log.Printf("xdesk-server listening on %s (db=%s)", cfg.Addr, cfg.DBPath)
	if err := httpSrv.ListenAndServe(); err != nil {
		log.Fatalf("server error: %v", err)
	}
}
