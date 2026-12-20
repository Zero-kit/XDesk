package main

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

func (s *Server) handleGetAdminSettings(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	if !claims.IsAdmin {
		writeErr(w, http.StatusForbidden, "admin_required")
		return
	}
	regOpen, _ := s.store.GetSetting("registration_open", "true")
	stunURL, turnURL, turnUser, turnPass := s.effectiveICEConfig()
	publicHost := s.effectivePublicHost()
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
		"public_host":        publicHost,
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
	if req.PublicHost != nil {
		hostStr := sanitizePublicHost(*req.PublicHost)
		dbVal := normalizeSettingValue(hostStr, sanitizePublicHost(s.cfg.PublicHost))
		if err := s.store.SetSetting("public_host", dbVal); err != nil {
			writeErr(w, http.StatusInternalServerError, "db_error")
			return
		}
		if s.relay != nil {
			if effHost := s.effectivePublicHost(); effHost != "" {
				s.relay.UpdateHost(effHost)
			}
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
		dbVal := normalizeSettingValue(portStr, s.cfg.TURNPublicPort)
		if err := s.store.SetSetting("turn_public_port", dbVal); err != nil {
			writeErr(w, http.StatusInternalServerError, "db_error")
			return
		}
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
		if pair.val != nil {
			dbVal := normalizeSettingValue(*pair.val, pair.envDefault)
			if err := s.store.SetSetting(pair.key, dbVal); err != nil {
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
	if err := s.store.DeleteUser(targetID); err != nil {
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
