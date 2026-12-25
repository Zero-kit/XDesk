package hostagent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"xdesk/server/internal/portforward"
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
)

type signalingEnvelope struct {
	Type            string          `json:"type"`
	Purpose         string          `json:"purpose,omitempty"`
	Error           string          `json:"error,omitempty"`
	ProtocolVersion int             `json:"protocol_version,omitempty"`
	From            string          `json:"from,omitempty"`
	To              string          `json:"to,omitempty"`
	SessionID       string          `json:"session_id,omitempty"`
	DeviceID        string          `json:"device_id,omitempty"`
	SourceDevice    string          `json:"source_device,omitempty"`
	Candidate       bool            `json:"candidate,omitempty"`
	CandidateFor    string          `json:"candidate_for,omitempty"`
	CandidatePeer   string          `json:"candidate_peer,omitempty"`
	Resolution      string          `json:"resolution,omitempty"`
	RefreshRate     int             `json:"refresh_rate,omitempty"`
	Codecs          string          `json:"codecs,omitempty"`
	LANIP           string          `json:"lan_ip,omitempty"`
	MACAddress      string          `json:"mac_address,omitempty"`
	Version         string          `json:"version,omitempty"`
	CPUPercent      *int            `json:"cpu_percent,omitempty"`
	MemPercent      *int            `json:"mem_percent,omitempty"`
	Payload         json.RawMessage `json:"payload,omitempty"`
}

func (a *Agent) runWebSocketLoop(ctx context.Context) error {
	a.ice.refresh(ctx, a.cfg.ServerURL, a.token)
	wsURL := stream.HostSignalURL(a.cfg.ServerURL, a.cfg.DeviceID)
	hdr := http.Header{"Authorization": {"Bearer " + a.token}}

	conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, hdr)
	if err != nil {
		return err
	}
	a.wsMu.Lock()
	a.ws = conn
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	a.wsMu.Unlock()
	defer func() {
		a.wsMu.Lock()
		a.ws = nil
		a.wsMu.Unlock()
		_ = conn.Close()
	}()

	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	var forward *portforward.HostSignaling
	if a.cfg.PortForward != nil {
		forward = portforward.NewHostSignaling(a.cfg.PortForward, a.cfg.ServerURL, a.token, func(msg portforward.Signal) {
			a.sendWS(signalingEnvelope{Type: msg.Type, Purpose: msg.Purpose, To: msg.To, SessionID: msg.SessionID,
				ProtocolVersion: msg.ProtocolVersion, Payload: msg.Payload, Error: msg.Error})
		}, a.ice.snapshot)
	}
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-t.C:
				cpuPct, memPct := CollectSystemMetrics()
				a.sendWS(signalingEnvelope{
					Type:        "device.heartbeat",
					Resolution:  screenResolution(),
					RefreshRate: PrimaryRefreshRate(),
					LANIP:       localLANIP(),
					Version:     Version,
					CPUPercent:  sampledPercent(cpuPct),
					MemPercent:  sampledPercent(memPct),
				})
			}
		}
	}()

	for {
		_, raw, err := stream.ReadWS(conn)
		if err != nil {
			return err
		}
		var env signalingEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			continue
		}
		if env.Purpose == portforward.Purpose || strings.HasPrefix(env.SessionID, "hl_pf_") {
			if forward != nil {
				forward.Handle(hbCtx, portforward.Signal{Type: env.Type, Purpose: env.Purpose, From: env.From, To: env.To,
					SessionID: env.SessionID, ProtocolVersion: env.ProtocolVersion, Payload: env.Payload})
			} else if env.Purpose == portforward.Purpose && env.From != "" && env.SessionID != "" &&
				env.ProtocolVersion == portforward.ProtocolVersion &&
				(env.Type == "quic.offer" || env.Type == "rtc.offer" || env.Type == "relay.request") {
				a.sendWS(signalingEnvelope{Type: "port_forward.error", Purpose: portforward.Purpose, To: env.From,
					SessionID: env.SessionID, ProtocolVersion: env.ProtocolVersion, Error: portforward.ErrDisabled.Error()})
			}
			continue
		}
		switch env.Type {
		case "ws.ready":
			if env.ProtocolVersion != 0 && env.ProtocolVersion != stream.ProtocolVersion {
				return fmt.Errorf("%w: server v%d, host v%d", stream.ErrProtocolMismatch, env.ProtocolVersion, stream.ProtocolVersion)
			}
			log.Printf("[host] signaling ready, waiting for controller connections")
			go func() { _, _ = CollectSystemMetrics() }()
		case "device.preview.req":
			go a.handlePreviewRequest(ctx)
		case "rtc.offer", "quic.offer", "relay.request":
			if env.From == "" || env.SessionID == "" {
				continue
			}
			slot := a.reservePeer(ctx, env)
			go a.connectPeer(slot, env)
		case "rtc.ice":
			a.handleRemoteICE(env)
		case "rtc.hangup":
			a.hangup(env)
		case "device.wake":
			if mac := strings.TrimSpace(env.MACAddress); mac != "" {
				go func(targetMAC, targetDev string) {
					if err := sendWakeOnLAN(targetMAC); err != nil {
						log.Printf("[wol] failed to wake %s (%s): %v", targetDev, targetMAC, err)
					} else {
						log.Printf("[wol] magic packet sent for %s (%s)", targetDev, targetMAC)
					}
				}(mac, env.DeviceID)
			}
		case "device.command":
			var cmd struct {
				Action string `json:"action"`
			}
			if err := json.Unmarshal(env.Payload, &cmd); err == nil {
				act := strings.ToLower(strings.TrimSpace(cmd.Action))
				if act == "restart" || act == "shutdown" {
					go func(action, id string) {
						err := executePowerAction(action)
						if err != nil {
							log.Printf("[command] power action=%s failed: %v", action, err)
						}
						a.sendWS(signalingEnvelope{Type: "device.command.ack", SessionID: id, Error: errString(err)})
					}(act, env.SessionID)
				}
			}
		}
	}
}

func (a *Agent) sendWS(env signalingEnvelope) {
	a.wsMu.Lock()
	defer a.wsMu.Unlock()
	if a.ws != nil {
		_ = a.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := a.ws.WriteJSON(env); err != nil {
			_ = a.ws.Close()
		}
	}
}
