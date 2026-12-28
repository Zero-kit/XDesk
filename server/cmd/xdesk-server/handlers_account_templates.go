package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

func (s *Server) handleForwardTemplate(w http.ResponseWriter, r *http.Request) {
	handleTemplate(s, w, r, "port_forward_rules", false, s.store.SaveForwardTemplate)
}

func (s *Server) handleTouchLayout(w http.ResponseWriter, r *http.Request) {
	handleTemplate(s, w, r, "touch_layouts", true, s.store.SaveTouchLayout)
}

func handleTemplate[Patch any](s *Server, w http.ResponseWriter, r *http.Request, scope string, touch bool,
	save func(context.Context, string, Patch, store.AuditLog) (store.TemplateMutation, error),
) {
	claims, _ := auth.FromContext(r.Context())
	audit := store.AuditLog{UserID: claims.UserID, SourceDevice: s.sessionDeviceName(claims.SessionID), RemoteIP: clientIP(r)}
	id := r.PathValue("id")
	var result store.TemplateMutation
	var err error
	if r.Method == http.MethodDelete {
		var expected *int64
		if r.URL.Query().Has("expected_rev") {
			revision, parseErr := strconv.ParseInt(r.URL.Query().Get("expected_rev"), 10, 64)
			if parseErr != nil || revision < 1 {
				writeErr(w, http.StatusBadRequest, "invalid_preference")
				return
			}
			expected = &revision
		}
		result, err = s.store.DeleteAccountTemplate(r.Context(), id, touch, expected, audit)
	} else {
		var patch *Patch
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&patch) != nil || patch == nil || decoder.Decode(new(any)) != io.EOF {
			writeErr(w, http.StatusBadRequest, "invalid_json")
			return
		}
		result, err = save(r.Context(), id, *patch, audit)
	}
	if err != nil {
		switch {
		case errors.Is(err, store.ErrInvalidPreference):
			writeErr(w, http.StatusBadRequest, "invalid_preference")
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "account_template_not_found")
		case errors.Is(err, store.ErrConflict):
			writeErr(w, http.StatusConflict, "account_template_changed")
		case errors.Is(err, store.ErrAccountTemplateLimit):
			writeErr(w, http.StatusConflict, "account_template_limit")
		default:
			writeErr(w, http.StatusInternalServerError, "db_error")
		}
		return
	}
	if result.Changed {
		s.hub.BroadcastAccountSync(claims.UserID, scope, result.SyncRev)
	}
	writeJSON(w, http.StatusOK, result)
}
