package main

import (
	"encoding/json"
	"errors"
	"net/http"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

func (s *Server) handleAccountSnapshot(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	snapshot, err := s.store.GetAccountSnapshot(r.Context(), claims.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, snapshot)
}

func (s *Server) handleAccountPreferencePatch(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	var req map[string]json.RawMessage
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	device := r.PathValue("deviceId")
	scope := "preferences"
	if device != "" {
		scope = "device_preferences"
	}
	patch := make(map[string]any, len(req))
	for k, raw := range req {
		switch raw[0] {
		case 'n':
			patch[k] = nil
		case 't', 'f':
			patch[k] = string(raw) == "true"
		case '"':
			var val string
			if err := json.Unmarshal(raw, &val); err != nil {
				writeErr(w, http.StatusBadRequest, "invalid_preference")
				return
			}
			patch[k] = val
		default:
			var val int64
			if err := json.Unmarshal(raw, &val); err != nil {
				writeErr(w, http.StatusBadRequest, "invalid_preference")
				return
			}
			patch[k] = val
		}
	}
	rev, changed, err := s.store.PatchAccountPreferences(r.Context(), claims.UserID, device, patch)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrInvalidPreference):
			writeErr(w, http.StatusBadRequest, "invalid_preference")
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "device_not_found")
		default:
			writeErr(w, http.StatusInternalServerError, "db_error")
		}
		return
	}
	if changed {
		s.hub.BroadcastAccountSync(claims.UserID, scope, rev)
	}
	writeJSON(w, http.StatusOK, map[string]any{"sync_rev": rev})
}
