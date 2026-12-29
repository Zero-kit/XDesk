package main

import (
	"net/http"
	"xdesk/server/internal/auth"
)

func (s *Server) handleAssistance(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	claims, _ := auth.FromContext(r.Context())
	code, ok := s.hub.IssueAssistance(claims.UserID, r.PathValue("id"), r.Method == http.MethodDelete)
	if !ok {
		writeErr(w, http.StatusConflict, "assistance_unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"code": code})
}
