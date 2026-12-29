package main

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

func (s *Server) adminAudit(r *http.Request, claims auth.Claims, action, detail string) store.AuditLog {
	return store.AuditLog{
		UserID: claims.UserID, SourceDevice: s.sessionDeviceName(claims.SessionID),
		RemoteIP: clientIP(r), Action: action, Detail: detail,
	}
}

func (s *Server) handleGetAdminSettings(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	if !claims.IsAdmin {
		writeErr(w, http.StatusForbidden, "admin_required")
		return
	}
	regOpen, _ := s.store.GetSetting("registration_open", "true")
	cfg := s.effectiveICEConfig()
	effSTUN, effTURN, _, _ := s.resolveEffectiveICE(r, cfg)
	users, _ := s.store.CountUsers()
	hosts, ctrls := s.hub.Stats()

	relayIP := ""
	minP, maxP := s.cfg.TURNMinPort, s.cfg.TURNMaxPort
	if s.relay != nil {
		relayIP = s.relay.CurrentRelayIP()
		minP, maxP = s.relay.PortRange()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"registration_open":     regOpen == "true",
		"total_users":           users,
		"online_hosts":          hosts,
		"online_controllers":    ctrls,
		"public_host":           cfg.publicHost,
		"stun_url":              cfg.stunURL,
		"turn_url":              cfg.turnURL,
		"turn_user":             cfg.turnUser,
		"turn_pass":             cfg.turnPass,
		"turn_public_port":      cfg.publicPort,
		"effective_stun_url":    effSTUN,
		"effective_turn_url":    effTURN,
		"embedded_turn_enabled": !s.cfg.DisableEmbeddedTURN,
		"turn_port":             s.cfg.TURNPort,
		"relay_ip":              relayIP,
		"turn_port_range":       fmt.Sprintf("%d-%d", minP, maxP),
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
		PublicHost       *string `json:"public_host"`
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
	changes := map[string]string{}
	if req.RegistrationOpen != nil {
		changes["registration_open"] = strconv.FormatBool(*req.RegistrationOpen)
	}
	if req.PublicHost != nil {
		changes["public_host"] = normalizeSettingValue(sanitizePublicHost(*req.PublicHost), sanitizePublicHost(s.cfg.PublicHost))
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
		changes["turn_public_port"] = normalizeSettingValue(portStr, s.cfg.TURNPublicPort)
	}
	for _, pair := range []struct {
		key        string
		val        *string
		envDefault string
	}{
		{"stun_url", req.STUNURL, s.cfg.STUNURL},
		{"turn_url", req.TURNURL, s.cfg.TURNURL},
		{"turn_user", req.TURNUser, s.cfg.TURNUser},
		{"turn_pass", req.TURNPass, s.cfg.TURNPass},
	} {
		if pair.val == nil {
			continue
		}
		if kind, url := strings.CutSuffix(pair.key, "_url"); url && strings.TrimSpace(*pair.val) != "" && relayURI(*pair.val, kind) == nil {
			writeErr(w, http.StatusBadRequest, "invalid_"+pair.key)
			return
		}
		changes[pair.key] = normalizeSettingValue(*pair.val, pair.envDefault)
	}
	keys := make([]string, 0, len(changes))
	for key := range changes {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	audit := s.adminAudit(r, claims, "admin.settings", strings.Join(keys, ", "))
	if err := s.store.AdminSetSettings(changes, audit); err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	if req.PublicHost != nil {
		s.refreshRelayHost()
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
	if !validNewPassword(w, req.Password) {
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
	audit := s.adminAudit(r, claims, "admin.user_create", fmt.Sprintf("%s · %s · admin=%t", user.Username, user.ID, user.IsAdmin))
	if err := s.store.AdminCreateUser(user, audit); err != nil {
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
	if !validNewPassword(w, req.NewPassword) {
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hash_error")
		return
	}
	audit := s.adminAudit(r, claims, "admin.user_password_reset", targetID)
	if err := s.store.AdminResetPassword(targetID, hash, audit); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "user_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	s.hub.DisconnectUser(targetID, "")
	s.wsRelay.DisconnectUser(targetID, "")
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
	audit := s.adminAudit(r, claims, "admin.user_delete", targetID)
	if err := s.store.AdminDeleteUser(targetID, audit); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "user_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	s.hub.DisconnectUser(targetID, "")
	s.wsRelay.DisconnectUser(targetID, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
