package main

import (
	"errors"
	"net/http"
	"strings"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

func writeUpdatePolicyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrInvalidUpdatePolicy):
		writeErr(w, http.StatusBadRequest, "invalid_update_policy")
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "device_not_found")
	case errors.Is(err, store.ErrForbidden):
		writeErr(w, http.StatusForbidden, "update_device_not_bound")
	case errors.Is(err, store.ErrUpdateChannelMismatch):
		writeErr(w, http.StatusConflict, "update_task_channel_mismatch")
	case errors.Is(err, store.ErrConflict):
		writeErr(w, http.StatusConflict, "update_policy_changed")
	default:
		writeErr(w, http.StatusInternalServerError, "db_error")
	}
}

func (s *Server) handleGetUpdatePolicies(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	policies, err := s.store.GetUpdatePolicies(claims.UserID, claims.SessionID)
	if err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, policies)
}

func (s *Server) handleSetDefaultUpdateChannel(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	var req struct {
		Channel string `json:"update_channel"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	changed, err := s.store.SetDefaultUpdateChannel(req.Channel, store.AuditLog{
		UserID: claims.UserID, SourceDevice: s.sessionDeviceName(claims.SessionID), RemoteIP: clientIP(r),
	})
	if err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	if changed {
		s.hub.BroadcastUpdatePolicies(claims.UserID)
	}
	s.handleGetUpdatePolicies(w, r)
}

func (s *Server) handleSetDeviceUpdatePolicy(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	var req struct {
		Channel *string `json:"update_channel"`
		Locked  bool    `json:"update_channel_locked"`
	}
	if err := decodeJSON(w, r, &req); err != nil || req.Channel == nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	err := s.store.SetDeviceUpdatePolicy(*req.Channel, req.Locked, store.AuditLog{
		UserID: claims.UserID, DeviceID: r.PathValue("id"),
		SourceDevice: s.sessionDeviceName(claims.SessionID), RemoteIP: clientIP(r),
	})
	if err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	s.hub.BroadcastUpdatePolicies(claims.UserID)
	s.handleGetUpdatePolicies(w, r)
}

func (s *Server) handleBindUpdateDevice(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	var req struct {
		DeviceID   string `json:"device_id"`
		Credential string `json:"device_credential"`
	}
	if err := decodeJSON(w, r, &req); err != nil || strings.TrimSpace(req.DeviceID) == "" ||
		len(req.Credential) < 32 || len(req.Credential) > 128 {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	if err := s.store.BindUpdateDevice(claims.UserID, claims.SessionID, req.DeviceID, auth.HashToken(req.Credential)); err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	s.handleGetUpdatePolicies(w, r)
}

func (s *Server) handleReportUpdatePolicy(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	var request struct {
		Channel   string `json:"channel"`
		Revision  *int64 `json:"revision"`
		Version   string `json:"version"`
		BuildCode int    `json:"build_code"`
		Installer string `json:"installer"`
	}
	if err := decodeJSON(w, r, &request); err != nil || request.Revision == nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	_, changed, err := s.store.ReportUpdatePolicy(claims.UserID, claims.SessionID, store.UpdateReceipt{
		Channel: request.Channel, Revision: *request.Revision, Version: request.Version, BuildCode: request.BuildCode, Installer: request.Installer,
	})
	if err != nil {
		writeUpdatePolicyError(w, err)
		return
	}
	if changed {
		s.hub.BroadcastUpdatePolicies(claims.UserID)
	}
	w.WriteHeader(http.StatusNoContent)
}
