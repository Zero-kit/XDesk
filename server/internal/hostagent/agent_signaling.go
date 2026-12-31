package hostagent

import (
	"context"
	"encoding/json"
	"log"
	"strconv"
	"strings"
	"time"
	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/hostcredential"

	"xdesk/server/internal/hostagent/hostnet"
	"xdesk/server/internal/hostagent/sysmetrics"
	"xdesk/server/internal/hostagent/winservice"

	"xdesk/server/internal/portforward"
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
)

type signalingEnvelope struct {
	Type    string `json:"type"`
	Purpose string `json:"purpose,omitempty"`
	Error   string `json:"error,omitempty"`

	From          string          `json:"from,omitempty"`
	To            string          `json:"to,omitempty"`
	SessionID     string          `json:"session_id,omitempty"`
	DeviceID      string          `json:"device_id,omitempty"`
	SourceDevice  string          `json:"source_device,omitempty"`
	Candidate     bool            `json:"candidate,omitempty"`
	CandidateFor  string          `json:"candidate_for,omitempty"`
	CandidatePeer string          `json:"candidate_peer,omitempty"`
	Resolution    string          `json:"resolution,omitempty"`
	RefreshRate   int             `json:"refresh_rate,omitempty"`
	Codecs        *string         `json:"codecs,omitempty"`
	LANIP         string          `json:"lan_ip,omitempty"`
	MACAddress    string          `json:"mac_address,omitempty"`
	Version       string          `json:"version,omitempty"`
	CPUPercent    *int            `json:"cpu_percent,omitempty"`
	MemPercent    *int            `json:"mem_percent,omitempty"`
	PrivacyActive *bool           `json:"privacy_active,omitempty"`
	Payload       json.RawMessage `json:"payload,omitempty"`
}

// A service can outlive the desktop app. Recheck its local grant before each
// automatic pairing, even if an older service worker is still connected.
func (a *Agent) accountAccessAllowed() bool {
	if !a.cfg.AccountAccess || a.cfg.SessionSettings == "" {
		return a.cfg.AccountAccess // standalone CLI has an explicit flag
	}
	return winservice.ApprovedAccount(a.cfg.SessionSettings, a.cfg.ServerURL, hostcredential.DeviceOwner(a.token, a.cfg.DeviceID))
}

// The hints describe this host process only. Every request is still checked
// against toolDenied and the active session's permissions.
func (a *Agent) signalingURL() string {
	endpoint := stream.HostSignalURL(a.cfg.ServerURL, a.cfg.DeviceID)
	if supportsAssistance() {
		endpoint += "&assistance=1"
	}
	return endpoint + "&files=" + strconv.FormatBool(a.toolDenied("files") == "") +
		"&terminal=" + strconv.FormatBool(a.toolDenied("terminal") == "")
}

func (a *Agent) runWebSocketLoop(ctx context.Context) error {
	// A service may still have the old command line after a failed restart.
	// Stay offline until it is rebound, even if a controller cached the key.
	if !a.accountAccessAllowed() {
		return nil
	}
	a.ice.RefreshIfDue(ctx, a.cfg.ServerURL, a.token, false)
	conn, err := stream.DialSignaling(ctx, a.signalingURL(), a.token)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	a.attachSignaling(conn)
	defer func() {
		a.wsMu.Lock()
		if a.ws == conn {
			a.ws = nil
		}
		a.wsMu.Unlock()
		_ = conn.Close()
	}()

	log.Printf("[host] signaling ready, waiting for controller connections")
	go func() { _, _ = sysmetrics.Collect() }()
	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	var forward *portforward.HostSignaling
	if a.cfg.PortForward != nil && !a.cfg.ConfirmConnections {
		forward = portforward.NewHostSignaling(a.cfg.PortForward, a.cfg.ServerURL, a.token, a.cfg.EndpointKey, func(msg portforward.Signal) {
			a.sendWS(signalingEnvelope{Type: msg.Type, Purpose: msg.Purpose, To: msg.To, SessionID: msg.SessionID,
				Payload: msg.Payload, Error: msg.Error})
		}, a.ice.Snapshot)
	}
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-t.C:
				if !a.accountAccessAllowed() {
					_ = conn.Close()
					return
				}
				cpuPct, memPct := sysmetrics.Collect()
				codecs := a.confirmedCodecs()
				a.sendWS(signalingEnvelope{
					Type:        "device.heartbeat",
					Codecs:      &codecs,
					Resolution:  screenResolution(),
					RefreshRate: PrimaryRefreshRate(),
					LANIP:       hostnet.LocalLANIP(),
					Version:     Version,
					CPUPercent:  sysmetrics.Percent(cpuPct),
					MemPercent:  sysmetrics.Percent(memPct),
				})
			}
		}
	}()

	read := stream.NewWSReader(conn)
	for {
		_, raw, err := read()
		if err != nil {
			return err
		}
		var env signalingEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			continue
		}
		switch env.Type {
		case "account.pair.request", "rtc.offer", "quic.offer", "relay.request", "device.preview.req", "device.command", "device.wake":
			if !a.accountAccessAllowed() {
				return nil
			}
		}
		if env.Type == "account.pair.request" {
			if env.From == "" && env.To == "" && env.Purpose == "" && endpointkey.AccountRequestID(env.SessionID) {
				if sealed, err := endpointkey.SealAccountPairing(a.cfg.EndpointKey, a.cfg.DeviceID, env.Payload); err == nil {
					a.sendWS(signalingEnvelope{Type: "account.pair.response", SessionID: env.SessionID, Payload: sealed})
				}
			}
			continue
		}
		if assistanceID(env.SessionID) {
			if env.Type == "rtc.hangup" {
				a.hangup(env)
			} else if validAssistanceRequest(env) {
				// A consent grant ends with this signaling connection, even
				// if the separate relay WebSocket is still open.
				slot := a.reservePeer(hbCtx, env)
				if slot == nil {
					a.sendWS(signalingEnvelope{Type: "rtc.hangup", To: env.From, SessionID: env.SessionID})
				} else {
					go a.connectPeer(slot, env)
				}
			}
			continue
		}
		if env.Purpose == portforward.Purpose || strings.HasPrefix(env.SessionID, "hl_pf_") {
			if forward != nil {
				forward.Handle(hbCtx, portforward.Signal{Type: env.Type, Purpose: env.Purpose, From: env.From, To: env.To,
					SessionID: env.SessionID, Payload: env.Payload})
			} else if env.Purpose == portforward.Purpose && env.From != "" && env.SessionID != "" &&

				(env.Type == "quic.offer" || env.Type == "rtc.offer" || env.Type == "relay.request") {
				a.sendWS(signalingEnvelope{Type: "port_forward.error", Purpose: portforward.Purpose, To: env.From,
					SessionID: env.SessionID, Error: portforward.ErrDisabled.Error()})
			}
			continue
		}
		if env.Type == "quic.offer" || env.Type == "rtc.offer" {
			payload, err := endpointkey.Open(a.cfg.EndpointKey, env.SessionID, env.Type, env.Payload)
			if err != nil {
				continue
			}
			env.Payload = payload
		}
		switch env.Type {
		case "device.preview.req":
			if a.cfg.ConfirmConnections {
				continue
			}
			if env.SessionID != "" {
				go a.capturePreviewRequest(hbCtx, env.SessionID, CapturePreviewJPEG)
			}
		case "rtc.offer", "quic.offer", "relay.request":
			if env.From == "" || env.SessionID == "" {
				continue
			}
			if slot := a.reservePeer(ctx, env); slot != nil {
				if a.cfg.ConfirmConnections {
					go func() {
						stop := context.AfterFunc(hbCtx, slot.cancel)
						defer stop()
						a.connectPeer(slot, env)
					}()
				} else {
					go a.connectPeer(slot, env)
				}
			}
		case "rtc.ice":
			a.handleRemoteICE(env)
		case "rtc.hangup":
			a.hangup(env)
		case "device.wake":
			if env.SessionID != "" && env.DeviceID != "" {
				go func(request signalingEnvelope) {
					err := hostnet.SendWakeOnLAN(request.MACAddress)
					if err != nil {
						log.Printf("[wol] failed to wake %s: %v", request.DeviceID, err)
					}
					a.sendWS(signalingEnvelope{Type: "device.wake.ack", SessionID: request.SessionID,
						DeviceID: request.DeviceID, Error: errString(err)})
				}(env)
			}
		case "device.command":
			if a.cfg.ConfirmConnections {
				a.sendWS(signalingEnvelope{Type: "device.command.ack", SessionID: env.SessionID, Error: "local_approval_required"})
				continue
			}
			if strings.TrimSpace(env.SessionID) == "" || (env.DeviceID != "" && env.DeviceID != a.cfg.DeviceID) {
				continue
			}
			var cmd struct {
				Action string `json:"action"`
			}
			if err := json.Unmarshal(env.Payload, &cmd); err == nil {
				act := strings.ToLower(strings.TrimSpace(cmd.Action))
				if act == "restart" || act == "shutdown" {
					go a.handleDevicePower(conn, act, env.SessionID)
				}
			}
		}
	}
}

func (a *Agent) attachSignaling(conn *websocket.Conn) {
	a.wsMu.Lock()
	defer a.wsMu.Unlock()
	a.ws = conn
	a.sendDevicePrivacyLocked(true)
}

// Called while changing the local outputs. Never wait for a network write
// here. Coalesce rapid toggles and sample the latest value under the writer
// lock so a delayed notification cannot override a newer state on reconnect.
func (a *Agent) setPrivacyActive(active bool) {
	if a.privacyActive.Swap(active) == active {
		return
	}
	a.refreshDisplayPower()
	if !a.privacyQueued.CompareAndSwap(false, true) {
		return
	}
	go func() {
		a.wsMu.Lock()
		defer a.wsMu.Unlock()
		// Release before loading the state so a concurrent change either
		// reaches this write or schedules the next one.
		a.privacyQueued.Store(false)
		a.sendDevicePrivacyLocked(false)
	}()
}

func (a *Agent) sendDevicePrivacyLocked(initial bool) {
	active := a.privacyActive.Load()
	if a.ws == nil || (!initial && active == a.wsPrivacy) {
		return
	}
	if a.sendWSLocked(signalingEnvelope{Type: "device.privacy", PrivacyActive: &active}) {
		a.wsPrivacy = active
	}
}

func (a *Agent) sendWS(env signalingEnvelope) bool {
	a.wsMu.Lock()
	defer a.wsMu.Unlock()
	return a.sendWSLocked(env)
}

func (a *Agent) sendWSLocked(env signalingEnvelope) bool {
	if env.Purpose != portforward.Purpose && (env.Type == "quic.answer" || env.Type == "rtc.answer") {
		payload, err := endpointkey.Seal(a.cfg.EndpointKey, env.SessionID, env.Type, env.Payload)
		if err != nil {
			return false
		}
		env.Payload = payload
	}
	if a.ws == nil {
		return false
	}
	_ = a.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := a.ws.WriteJSON(env); err != nil {
		_ = a.ws.Close()
		a.ws = nil
		return false
	}
	return true
}
