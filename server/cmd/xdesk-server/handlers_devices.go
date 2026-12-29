package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/messages"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/store"
)

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	devices, err := s.store.ListDevices(claims.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	controllers := s.hub.OnlineMobileControllers(claims.UserID)
	for i := range devices {
		devices[i].Online, devices[i].PrivacyActive = s.hub.HostPresence(claims.UserID, devices[i].ID)
		devices[i].ControllerOnline = controllers[devices[i].ID]
		if devices[i].Online {
			devices[i].CPUPercent, devices[i].MemPercent = s.hub.GetHostMetrics(claims.UserID, devices[i].ID)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (s *Server) handleGetDevicePreview(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	deviceID := r.PathValue("id")
	dev, err := s.store.GetDevice(claims.UserID, deviceID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "device_not_found")
		return
	}
	if !dev.AllowRemoteControl {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	force := r.URL.Query().Get("refresh") == "1"
	data, ok := s.hub.GetOrRequestPreview(r.Context(), claims.UserID, deviceID, force)
	if !ok || len(data) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleUploadDevicePreview(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	deviceID := r.PathValue("id")
	dev, err := s.store.GetDevice(claims.UserID, deviceID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "device_not_found")
		return
	}
	requestID := r.Header.Get("X-XDesk-Preview-Request")
	if !dev.AllowRemoteControl || !s.hub.ExpectsPreview(claims.UserID, deviceID, requestID) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 256*1024+1))
	if err != nil || len(body) < 4 || len(body) > 256*1024 || body[0] != 0xFF || body[1] != 0xD8 {
		writeErr(w, http.StatusBadRequest, "invalid_jpeg")
		return
	}
	s.hub.StorePreview(claims.UserID, deviceID, requestID, body)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRegisterDevice(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	var req struct {
		ID                 string  `json:"id"`
		Name               string  `json:"name"`
		OS                 string  `json:"os"`
		GPU                string  `json:"gpu"`
		Resolution         string  `json:"resolution"`
		RefreshRate        int     `json:"refresh_rate"`
		Codecs             *string `json:"codecs"`
		AllowRemoteControl *bool   `json:"allow_remote_control"`
		MACAddress         string  `json:"mac_address"`
		LANIP              string  `json:"lan_ip"`
		Version            string  `json:"version"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		req.ID = auth.RandomID("dev")
	}
	if strings.TrimSpace(req.Name) == "" {
		req.Name = messages.Text("unnamed_device", nil, "XDesk", wantsEnglish(r))
	}
	devID := strings.TrimSpace(req.ID)
	if claims.HostDeviceID != "" && (claims.HostDeviceID != devID || req.AllowRemoteControl != nil) {
		writeErr(w, http.StatusForbidden, "forbidden")
		return
	}
	allow := true
	if req.AllowRemoteControl != nil {
		allow = *req.AllowRemoteControl
	} else if existing, gerr := s.store.GetDevice(claims.UserID, devID); gerr == nil {
		// Preserve existing remote-control preference when caller omits the field.
		allow = existing.AllowRemoteControl
	}
	lanIP := strings.TrimSpace(req.LANIP)
	if net.ParseIP(lanIP) == nil {
		lanIP = ""
	}
	var codecs string
	if req.Codecs != nil {
		codecs = strings.TrimSpace(*req.Codecs)
	}
	report := store.Device{
		ID:                 devID,
		UserID:             claims.UserID,
		Name:               strings.TrimSpace(req.Name),
		OS:                 req.OS,
		GPU:                req.GPU,
		Resolution:         req.Resolution,
		RefreshRate:        req.RefreshRate,
		Codecs:             codecs,
		CodecsReported:     req.Codecs != nil,
		AllowRemoteControl: allow,
		MACAddress:         req.MACAddress,
		LANIP:              lanIP,
		Version:            strings.TrimSpace(req.Version),
	}
	var dev store.Device
	var err error
	if claims.HostDeviceID != "" {
		dev, err = s.store.ReportHostDevice(report, claims.SessionID)
	} else {
		dev, err = s.store.UpsertDevice(report)
	}
	if err != nil {
		if errors.Is(err, store.ErrForbidden) {
			writeErr(w, http.StatusForbidden, "device_owned_by_another_account")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	if !dev.AllowRemoteControl {
		s.hub.DisconnectHost(claims.UserID, dev.ID)
	}
	dev.Online, dev.PrivacyActive = s.hub.HostPresence(claims.UserID, dev.ID)
	dev.ControllerOnline = s.hub.OnlineMobileControllers(claims.UserID)[dev.ID]
	s.hub.BroadcastDeviceUpdate(claims.UserID, dev.ID)
	writeJSON(w, http.StatusOK, map[string]any{"device": dev})
}

func (s *Server) handleUpdateDevice(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	deviceID := r.PathValue("id")
	var req struct {
		Name               *string `json:"name"`
		AllowRemoteControl *bool   `json:"allow_remote_control"`
		Resolution         *string `json:"resolution"`
		RefreshRate        *int    `json:"refresh_rate"`
		GPU                *string `json:"gpu"`
		Codecs             *string `json:"codecs"`
		GroupName          *string `json:"group_name"`
		Notes              *string `json:"notes"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	dev, err := s.store.UpdateDevice(claims.UserID, deviceID, store.DevicePatch{
		Name:               req.Name,
		AllowRemoteControl: req.AllowRemoteControl,
		Resolution:         req.Resolution,
		RefreshRate:        req.RefreshRate,
		GPU:                req.GPU,
		Codecs:             req.Codecs,
		GroupName:          req.GroupName,
		Notes:              req.Notes,
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "device_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	_ = s.store.AddAuditLog(store.AuditLog{
		UserID:       claims.UserID,
		DeviceID:     dev.ID,
		DeviceName:   dev.Name,
		SourceDevice: s.sessionDeviceName(claims.SessionID),
		Action:       "device.update",
		RemoteIP:     clientIP(r),
		Detail:       "更新设备名称/分组/备注或被控配置",
	})
	if !dev.AllowRemoteControl {
		s.hub.DisconnectHost(claims.UserID, dev.ID)
	}
	dev.Online, dev.PrivacyActive = s.hub.HostPresence(claims.UserID, dev.ID)
	dev.ControllerOnline = s.hub.OnlineMobileControllers(claims.UserID)[dev.ID]
	s.hub.BroadcastDeviceUpdate(claims.UserID, dev.ID)
	writeJSON(w, http.StatusOK, map[string]any{"device": dev})
}

func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	deviceID := r.PathValue("id")
	dev, _ := s.store.GetDevice(claims.UserID, deviceID)
	revision, err := s.store.DeleteDevice(claims.UserID, deviceID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "device_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	_ = s.store.AddAuditLog(store.AuditLog{
		UserID:       claims.UserID,
		DeviceID:     deviceID,
		DeviceName:   dev.Name,
		SourceDevice: s.sessionDeviceName(claims.SessionID),
		Action:       "device.delete",
		RemoteIP:     clientIP(r),
		Detail:       "移除设备",
	})
	s.hub.DisconnectHost(claims.UserID, deviceID)
	s.hub.BroadcastAccountSync(claims.UserID, "all", revision)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleWakeDevice(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	deviceID := r.PathValue("id")
	dev, err := s.store.GetDevice(claims.UserID, deviceID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "device_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	mac := strings.TrimSpace(dev.MACAddress)
	if mac == "" {
		writeErr(w, http.StatusBadRequest, "device_mac_unavailable")
		return
	}
	relayed, err := s.hub.SendWakeToOnlineHosts(r.Context(), claims.UserID, dev.ID, mac)
	if err != nil {
		switch {
		case errors.Is(err, signaling.ErrWakeOffline):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, signaling.ErrWakeFailed):
			writeErr(w, http.StatusBadGateway, err.Error())
		default:
			writeErr(w, http.StatusGatewayTimeout, signaling.ErrWakeTimeout.Error())
		}
		return
	}
	_ = s.store.AddAuditLog(store.AuditLog{
		UserID:       claims.UserID,
		DeviceID:     dev.ID,
		DeviceName:   dev.Name,
		SourceDevice: s.sessionDeviceName(claims.SessionID),
		Action:       "device.wake",
		RemoteIP:     clientIP(r),
		Detail:       "WoL 唤醒包已发送",
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"relayed_hosts": relayed,
	})
}

func (s *Server) handleDeviceCommand(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	deviceID := r.PathValue("id")
	var req struct {
		Action string `json:"action"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	var hostAction, auditAction, detail string
	switch action {
	case "reboot", "restart":
		hostAction = "restart"
		auditAction = "device.reboot"
		detail = "远程重启设备"
	case "shutdown":
		hostAction = "shutdown"
		auditAction = "device.shutdown"
		detail = "远程关闭设备"
	default:
		writeErr(w, http.StatusBadRequest, "unsupported_action")
		return
	}

	dev, err := s.store.GetDevice(claims.UserID, deviceID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "device_not_found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	if !dev.AllowRemoteControl {
		writeErr(w, http.StatusForbidden, "host_remote_control_disabled")
		return
	}
	if err := s.hub.SendDevicePower(r.Context(), claims.UserID, dev.ID, hostAction); err != nil {
		switch {
		case errors.Is(err, signaling.ErrPowerHostOffline):
			writeErr(w, http.StatusConflict, err.Error())
		case errors.Is(err, signaling.ErrPowerFailed):
			writeErr(w, http.StatusBadGateway, err.Error())
		case errors.Is(err, signaling.ErrPowerTimeout):
			writeErr(w, http.StatusGatewayTimeout, err.Error())
		}
		return
	}
	_ = s.store.AddAuditLog(store.AuditLog{
		UserID:       claims.UserID,
		DeviceID:     dev.ID,
		DeviceName:   dev.Name,
		SourceDevice: s.sessionDeviceName(claims.SessionID),
		Action:       auditAction,
		RemoteIP:     clientIP(r),
		Detail:       detail,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	q := r.URL.Query()
	var ts, id int64
	if q.Has("before") || q.Has("id") {
		var e1, e2 error
		ts, e1 = strconv.ParseInt(q.Get("before"), 10, 64)
		id, e2 = strconv.ParseInt(q.Get("id"), 10, 64)
		if e1 != nil || e2 != nil || id <= 0 {
			writeErr(w, 400, "invalid_cursor")
			return
		}
	}
	logs, err := s.store.AuditPage(claims.UserID, 101, ts, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error")
		return
	}
	w.Header().Add("Vary", "Accept-Language")
	writeJSON(w, http.StatusOK, map[string]any{"logs": localizedAudit(logs[:min(len(logs), 100)], wantsEnglish(r)), "more": len(logs) > 100})
}
