package main

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/messages"
	"xdesk/server/internal/store"
	"xdesk/server/internal/stream"
)

type authRequest struct {
	SetupToken string `json:"setup_token"`
	Code       string `json:"code"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	DeviceName string `json:"device_name"`
	ClientInfo string `json:"client_info"`
}

func clientIP(r *http.Request) string {
	return stream.ClientIP(r)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !auth.ValidSessionStart(r) {
		writeErr(w, http.StatusForbidden, "invalid_request")
		return
	}
	if !s.authLimiter.allow("reg:"+clientIP(r), 10) {
		writeErr(w, http.StatusTooManyRequests, "too_many_requests")
		return
	}
	var req authRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	req.Username = strings.TrimSpace(strings.ToLower(req.Username))
	if len(req.Username) < 2 {
		writeErr(w, http.StatusBadRequest, "username_too_short")
		return
	}
	if !validNewPassword(w, req.Password) {
		return
	}

	if !s.canRegister(req.SetupToken) {
		writeErr(w, http.StatusForbidden, "registration_closed")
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
	}, req.SetupToken != "")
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

	if user.IsAdmin {
		s.setupDigest.Store(nil)
		s.autoDetectNetworkOnFirstAdmin(r)
	}
	s.issueSessionResponse(w, r, user, req.DeviceName, req.ClientInfo, store.SecondFactor{}, store.SecondFactor{}, false)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !auth.ValidSessionStart(r) {
		writeErr(w, http.StatusForbidden, "invalid_request")
		return
	}
	if !s.authLimiter.allow("login:"+clientIP(r), 20) {
		writeErr(w, http.StatusTooManyRequests, "too_many_requests")
		return
	}
	var req authRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	if !s.loginAccounts.allow(loginAccountKey(req.Username), accountLoginLimit) {
		writeErr(w, http.StatusTooManyRequests, "too_many_requests")
		return
	}
	if len(req.Password) > auth.MaxPasswordBytes {
		writeErr(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	devLabel := strings.TrimSpace(req.DeviceName)
	if devLabel == "" {
		devLabel = messages.Text("web_client", nil, "Web", wantsEnglish(r))
	}
	user, err := s.store.GetUserByUsername(req.Username)
	validPassword := auth.VerifyLoginPassword(user.PasswordHash, req.Password)
	if err != nil || !validPassword {
		if err == nil {
			_ = s.store.AddAuditLog(store.AuditLog{
				UserID:       user.ID,
				SourceDevice: devLabel,
				Action:       "auth.login_failed",
				RemoteIP:     clientIP(r),
				Detail:       "账号密码校验失败",
			})
		}
		writeErr(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	factor, err := s.store.SecondFactor(user.ID)
	if err != nil {
		writeErr(w, 500, "db_error")
		return
	}
	next := factor
	if factor.Sealed != "" {
		if req.Code == "" {
			writeErr(w, 403, "factor_required")
			return
		}
		if !s.authLimiter.allow("factor:"+user.ID, 10) {
			writeErr(w, 429, "too_many_requests")
			return
		}
		var ok bool
		next, ok = s.auth.VerifyFactor(user.ID, factor, req.Code)
		if !ok {
			writeErr(w, 403, "invalid_factor")
			return
		}
	}
	s.issueSessionResponse(w, r, user, req.DeviceName, req.ClientInfo, factor, next, true)
}

func (s *Server) issueSessionResponse(w http.ResponseWriter, r *http.Request, user store.User, deviceName, clientInfo string, factor, next store.SecondFactor, login bool) {
	w.Header().Set("Cache-Control", "no-store")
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
	deviceName = strings.TrimSpace(deviceName)
	if deviceName == "" {
		deviceName = messages.Text("web_client", nil, "Web", wantsEnglish(r))
	}
	ua := strings.TrimSpace(clientInfo)
	if ua == "" {
		ua = r.UserAgent()
	}
	now := time.Now().Unix()
	if err := s.store.CreateLogin(store.Session{
		ID:         sessID,
		UserID:     user.ID,
		TokenHash:  auth.HashToken(token),
		DeviceName: deviceName,
		UserAgent:  ua,
		CreatedAt:  now,
		LastSeenAt: now,
	}, user.PasswordHash, factor, next); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, 403, "invalid_factor")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}

	if login {
		_ = s.store.AddAuditLog(store.AuditLog{
			UserID:       user.ID,
			SourceDevice: deviceName,
			Action:       "auth.login",
			RemoteIP:     clientIP(r),
			Detail:       "账号登录成功",
		})
	}
	if auth.StartBrowserSession(w, r, token) {
		writeJSON(w, http.StatusOK, map[string]any{"session_id": sessID, "user": user, "cookie": true})
		return
	}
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

func (s *Server) handleWSTicket(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	ticket, err := s.auth.IssueWSTicket(claims)
	if errors.Is(err, auth.ErrWSTicketLimit) {
		writeErr(w, http.StatusTooManyRequests, "too_many_requests")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket": ticket,
	})
}

func validNewPassword(w http.ResponseWriter, password string) bool {
	switch {
	case len(password) > auth.MaxPasswordBytes:
		writeErr(w, http.StatusBadRequest, "password_max_72_bytes")
	case utf8.RuneCountInString(password) < 15:
		writeErr(w, http.StatusBadRequest, "password_min_15")
	default:
		return true
	}
	return false
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	if !s.authLimiter.allow("password:"+claims.UserID, 10) {
		writeErr(w, http.StatusTooManyRequests, "too_many_requests")
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	if !validNewPassword(w, req.NewPassword) {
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
	s.wsRelay.DisconnectUser(claims.UserID, claims.SessionID)
	_ = s.store.AddAuditLog(store.AuditLog{
		UserID:       claims.UserID,
		SourceDevice: s.sessionDeviceName(claims.SessionID),
		Action:       "auth.password",
		RemoteIP:     clientIP(r),
		Detail:       "修改账号密码并注销其他会话",
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) sessionDeviceName(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	sess, err := s.store.GetSession(sessionID)
	if err != nil {
		return ""
	}
	return sess.DeviceName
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
	targetSess, _ := s.store.GetSession(id)
	if err := s.store.DeleteSession(claims.UserID, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "session_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	s.hub.DisconnectSession(claims.UserID, id)
	s.wsRelay.DisconnectSession(claims.UserID, id)
	_ = s.store.AddAuditLog(store.AuditLog{
		UserID:       claims.UserID,
		SourceDevice: s.sessionDeviceName(claims.SessionID),
		DeviceName:   targetSess.DeviceName,
		Action:       "auth.session_revoke",
		RemoteIP:     clientIP(r),
		Detail:       "强制下线登录会话",
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
