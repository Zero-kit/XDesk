package main

import (
	"net/http"
	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

func (s *Server) hostCredentialGateway(account http.Handler) http.Handler {
	host := http.NewServeMux()
	host.HandleFunc("GET /api/ice", s.handleICE)
	host.HandleFunc("DELETE /api/devices/{id}/host-credential", s.handleRevokeHostCredential)
	host.HandleFunc("POST /api/devices/register", s.handleRegisterDevice)
	host.HandleFunc("POST /api/devices/{id}/preview", func(w http.ResponseWriter, r *http.Request) {
		c, _ := auth.FromContext(r.Context())
		if r.PathValue("id") != c.HostDeviceID {
			writeErr(w, http.StatusForbidden, "forbidden")
			return
		}
		s.handleUploadDevicePreview(w, r)
	})
	host.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { writeErr(w, http.StatusForbidden, "forbidden") })
	return s.auth.HostGateway(host, account)
}

func (s *Server) handleHostCredential(w http.ResponseWriter, r *http.Request) {
	c, _ := auth.FromContext(r.Context())
	token, err := s.auth.HostCredential(c.UserID, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusForbidden, "host_remote_control_disabled")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"token": token})
}

func (s *Server) handleRevokeHostCredential(w http.ResponseWriter, r *http.Request) {
	c, _ := auth.FromContext(r.Context())
	id := r.PathValue("id")
	if c.HostDeviceID != "" {
		if id != c.HostDeviceID || s.store.RetireHostGrant(c.UserID, id, c.SessionID) != nil {
			writeErr(w, http.StatusForbidden, "forbidden")
			return
		}
		s.hub.DisconnectSession(c.UserID, c.SessionID)
		s.wsRelay.DisconnectSession(c.UserID, c.SessionID)
	} else {
		disabled := false
		if _, err := s.store.UpdateDevice(c.UserID, id, store.DevicePatch{AllowRemoteControl: &disabled}); err != nil {
			writeErr(w, http.StatusNotFound, "device_not_found")
			return
		}
		s.hub.DisconnectHost(c.UserID, id)
	}
	s.hub.BroadcastDeviceUpdate(c.UserID, id)
	_ = s.store.AddAuditLog(store.AuditLog{UserID: c.UserID, DeviceID: id, Action: "device.host_revoke", RemoteIP: clientIP(r)})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
