package main

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/store"
)

func (s *Server) handleAccountPairing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	c, _ := auth.FromContext(r.Context())
	device, err := s.store.GetDevice(c.UserID, r.PathValue("id"))
	if err != nil || !device.AllowRemoteControl {
		writeErr(w, http.StatusForbidden, signaling.ErrPairingForbidden.Error())
		return
	}
	var req struct {
		PublicKey string `json:"public_key"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || !endpointkey.ValidAccountPublicKey(req.PublicKey) {
		writeErr(w, http.StatusBadRequest, "invalid_pairing_request")
		return
	}
	sealed, err := s.hub.RequestAccountPairing(r.Context(), c.UserID, device.ID, req.PublicKey)
	if err != nil {
		switch err {
		case signaling.ErrPairingForbidden:
			writeErr(w, http.StatusForbidden, err.Error())
		case signaling.ErrPairingOffline:
			writeErr(w, http.StatusServiceUnavailable, err.Error())
		case signaling.ErrPairingBusy:
			writeErr(w, http.StatusTooManyRequests, err.Error())
		case signaling.ErrPairingTimeout:
			writeErr(w, http.StatusGatewayTimeout, err.Error())
		default:
			writeErr(w, http.StatusBadGateway, signaling.ErrPairingFailed.Error())
		}
		return
	}
	// Revocation while waiting for the host must also stop this response.
	session, err := s.store.GetSession(c.SessionID)
	if err != nil || session.UserID != c.UserID || c.ExpiresAt <= time.Now().Unix() {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	_ = s.store.AddAuditLog(store.AuditLog{
		UserID: c.UserID, DeviceID: device.ID, DeviceName: device.Name,
		Action: "device.account_pair", SourceDevice: session.DeviceName, RemoteIP: clientIP(r),
	})
	writeJSON(w, http.StatusOK, map[string]string{"sealed": sealed})
}
