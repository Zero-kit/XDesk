package signaling

import (
	"fmt"
	"time"

	"xdesk/server/internal/store"
	"xdesk/server/internal/stream"
)

func formatAuditDuration(d time.Duration) string {
	sec := int(d.Seconds())
	if sec < 1 {
		sec = 1
	}
	if sec < 60 {
		return fmt.Sprintf("%d 秒", sec)
	}
	min := sec / 60
	remSec := sec % 60
	if min < 60 {
		if remSec == 0 {
			return fmt.Sprintf("%d 分钟", min)
		}
		return fmt.Sprintf("%d 分 %d 秒", min, remSec)
	}
	hour := min / 60
	remMin := min % 60
	if remMin == 0 {
		return fmt.Sprintf("%d 小时", hour)
	}
	return fmt.Sprintf("%d 小时 %d 分", hour, remMin)
}

// An offer is a route, not necessarily a new user session. A candidate
// points to the exact ownership generation that admitted it. A promotion
// copies that generation, so stale siblings cannot claim its successor.
type controllerAudit struct {
	since  time.Time
	origin store.AuditLog
	tool   string // empty for a desktop, immutable throughout handover
}

func controllerMode(msg *Message, tool string) (mode, action string) {
	action = "发起远程桌面连接"
	switch msg.Type {
	case "quic.offer":
		return "QUIC 直连", action
	case "relay.request":
		switch tool {
		case "workspace":
			return "多屏与启动器", "打开设备工作台"
		case "files":
			return "文件管理", "发起独立文件管理连接"
		case "terminal":
			return "远程终端", "发起远程终端连接"
		}
		return "WS 中转", action
	default:
		return "WebRTC", action
	}
}

func (h *Hub) trackControllerConnect(sender, target *peer, dev store.Device, msg *Message) string {
	var tool string
	if msg.Type == "relay.request" {
		var valid bool
		tool, valid = stream.RelayTool(msg.Payload)
		if !valid || msg.Candidate || (target.mobileHost && tool != "") {
			return "invalid_relay_session"
		}
	}
	mode, action := controllerMode(msg, tool)
	h.mu.Lock()
	room := h.rooms[sender.userID]
	if room == nil || room.controllers[sender.id] != sender || room.hosts[dev.ID] != target {
		h.mu.Unlock()
		return "target_offline"
	}
	same := sender.activeAudit != nil && sender.auditSessionID == msg.SessionID && sender.auditTargetID == dev.ID
	if same && sender.activeAudit.tool != tool {
		h.mu.Unlock()
		return "invalid_relay_session"
	}
	var closed, opened *store.AuditLog
	var ended endedTools
	if msg.Candidate {
		parent := room.auditPeer(sender, dev.ID, msg.CandidateFor)
		route := h.relays[forwardKey{sender.userID, msg.CandidateFor}]
		if parent == nil || parent.activeAudit == nil || parent.activeAudit.tool != "" ||
			route == nil || route.controller != parent || route.host != target ||
			sender.activeAudit != nil || msg.SessionID == "" || msg.SessionID == msg.CandidateFor {
			h.mu.Unlock()
			return "invalid_relay_session"
		}
		msg.CandidatePeer = parent.id
		sender.candidateOf = parent.activeAudit
	} else if msg.Type == "relay.request" {
		var ok bool
		ended, ok = h.openDesktopRelayLocked(sender, target, msg.SessionID)
		if !ok {
			h.mu.Unlock()
			return "invalid_relay_session"
		}
	} else if sender.activeAudit != nil {
		// A foreground offer on this socket replaces its old WS route.
		// Background probes on a separate socket keep their parent's WS.
		ended = h.closePeerRelaysLocked(sender)
	}
	if !msg.Candidate && !same {
		reason := "远程连接已断开"
		if sender.auditTargetID != dev.ID {
			reason = "切换目标断开"
		}
		closed = sender.finishAudit(reason)
		opened = &store.AuditLog{
			UserID: sender.userID, DeviceID: dev.ID, DeviceName: dev.Name,
			SourceDevice: sender.sourceDevice, RemoteIP: sender.remoteIP,
			Action: "session.connect", Detail: action + " (" + mode + ")",
		}
		sender.activeAudit = &controllerAudit{since: time.Now(), origin: *opened, tool: tool}
	}
	sender.auditSessionID, sender.auditTargetID, sender.activeMode = msg.SessionID, dev.ID, mode
	h.mu.Unlock()
	ended.log("controller", "route_replaced")
	h.writeControllerAudit(closed)
	h.writeControllerAudit(opened)
	return ""
}

// Resolve either end of a handover without trusting peer IDs supplied by
// the caller. Reject ambiguity if two sockets use the same session ID.
// Caller holds Hub.mu.
func (room *userRoom) auditPeer(sender *peer, deviceID, session string) *peer {
	if room == nil || session == "" || sender.sessionID == "" || room.controllers[sender.id] != sender {
		return nil
	}
	var found *peer
	for _, p := range room.controllers {
		if p != sender && p.userID == sender.userID && p.sessionID == sender.sessionID &&
			p.auditTargetID == deviceID && p.auditSessionID == session {
			if found != nil {
				return nil
			}
			found = p
		}
	}
	return found
}

func (h *Hub) trackControllerHangup(p *peer, msg Message) {
	h.mu.Lock()
	if p.auditTargetID != msg.To || p.auditSessionID != msg.SessionID {
		h.mu.Unlock()
		return
	}
	if msg.SuccessorSessionID != "" && msg.SessionID != "" && p.activeAudit != nil {
		room := h.rooms[p.userID]
		next := room.auditPeer(p, msg.To, msg.SuccessorSessionID)
		if next != nil && next.activeAudit == nil && next.candidateOf == p.activeAudit {
			owner := *p.activeAudit
			next.activeAudit, next.candidateOf = &owner, nil
			p.activeAudit = nil
		}
	}
	ended := h.closePeerRelaysLocked(p)
	entry := p.finishAudit("主动断开远程连接")
	h.mu.Unlock()
	ended.log("controller", "hangup")
	h.writeControllerAudit(entry)
}

func (h *Hub) logControllerDisconnect(p *peer, reason string) {
	h.mu.Lock()
	ended := h.closePeerRelaysLocked(p)
	entry := p.finishAudit(reason)
	h.mu.Unlock()
	ended.log("controller", "disconnect")
	h.writeControllerAudit(entry)
}

// Caller holds Hub.mu. Clear the routing identity even for abandoned
// candidates and the old leg of a successful handover.
func (p *peer) finishAudit(reason string) *store.AuditLog {
	owner, mode := p.activeAudit, p.activeMode
	p.activeAudit, p.candidateOf, p.quicHost = nil, nil, nil
	p.auditSessionID, p.auditTargetID, p.activeMode = "", "", ""
	if owner == nil {
		return nil
	}
	entry := owner.origin
	entry.Action = "session.disconnect"
	entry.Detail = reason + " (" + mode + ") · 耗时 " + formatAuditDuration(time.Since(owner.since))
	return &entry
}

func (h *Hub) writeControllerAudit(entry *store.AuditLog) {
	if entry != nil {
		_ = h.store.AddAuditLog(*entry)
	}
}

// Accept only known events from the registered host. Never persist shell
// input, output, or user-supplied error strings in the audit trail.
var toolAuditDetails = map[string]string{
	"app.start": "已请求启动授权应用", "app.failed": "应用启动失败",
	"terminal.open":              "已打开远程终端（普通用户）",
	"terminal.close":             "远程终端已退出",
	"terminal.failed":            "远程终端启动失败",
	"terminal.denied":            "被控端拒绝远程终端",
	"files.denied":               "被控端拒绝文件管理",
	"files.active":               "已切换到文件管理",
	"terminal.active":            "已切换到远程终端",
	"files.upload.ok":            "文件上传已保存到被控端",
	"files.upload.failed":        "文件上传失败",
	"files.download.ok":          "被控端已发送全部文件数据",
	"files.download.failed":      "文件下载失败",
	"files.download.interrupted": "文件下载已中断",
	"files.delete.ok":            "文件删除操作成功",
	"files.delete.failed":        "文件删除失败",
	"files.rename.ok":            "文件重命名成功",
	"files.rename.failed":        "文件重命名失败",
}

// Resolve the source from the controller that requested the session for this host.
func (h *Hub) toolAuditSource(host *peer, relayID string) (device, ip string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	room := h.rooms[host.userID]
	if room == nil || room.hosts[host.deviceID] != host {
		return "", ""
	}
	var source *peer
	for _, controller := range room.controllers {
		if controller.auditSessionID == relayID && controller.auditTargetID == host.deviceID {
			if source != nil {
				return "", ""
			}
			source = controller
		}
	}
	if source != nil {
		return source.sourceDevice, source.remoteIP
	}
	return "", ""
}
