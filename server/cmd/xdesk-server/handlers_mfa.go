package main

import (
	"net/http"
	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

func (s *Server) handleFactor(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	c, _ := auth.FromContext(r.Context())
	f, err := s.store.SecondFactor(c.UserID)
	if err != nil {
		writeErr(w, 500, "db_error")
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]bool{"enabled": f.Sealed != ""})
		return
	}
	if !s.authLimiter.allow("manage-factor:"+c.UserID, 10) {
		writeErr(w, 429, "too_many_requests")
		return
	}
	var body struct{ Action, Password, Ticket, Code string }
	if decodeJSON(w, r, &body) != nil {
		writeErr(w, 400, "invalid_json")
		return
	}
	user, err := s.store.GetUserByID(c.UserID)
	if err != nil || !auth.VerifyPassword(user.PasswordHash, body.Password) {
		writeErr(w, 403, "invalid_current_password")
		return
	}
	var next store.SecondFactor
	var codes []string
	switch {
	case body.Action == "begin" && f.Sealed == "":
		key, ticket, err := s.auth.BeginFactor(c)
		if err != nil {
			writeErr(w, 500, "factor_error")
			return
		}
		writeJSON(w, 200, map[string]string{"secret": key, "ticket": ticket})
		return
	case body.Action == "enable" && f.Sealed == "":
		next, codes, err = s.auth.ConfirmFactor(c, body.Ticket, body.Code)
		if err != nil {
			writeErr(w, 400, "invalid_factor")
			return
		}
	case body.Action == "disable" && f.Sealed != "":
		if _, ok := s.auth.VerifyFactor(c.UserID, f, body.Code); !ok {
			writeErr(w, 400, "invalid_factor")
			return
		}
	default:
		writeErr(w, 409, "factor_state_changed")
		return
	}
	if err = s.store.ChangeFactor(c.UserID, c.SessionID, user.PasswordHash, f, next); err != nil {
		writeErr(w, 409, "factor_state_changed")
		return
	}
	s.hub.DisconnectUser(c.UserID, c.SessionID)
	s.wsRelay.DisconnectUser(c.UserID, c.SessionID)
	_ = s.store.AddAuditLog(store.AuditLog{UserID: c.UserID, Action: "auth.totp_" + body.Action, RemoteIP: clientIP(r)})
	writeJSON(w, 200, map[string]any{"enabled": next.Sealed != "", "codes": codes})
}
