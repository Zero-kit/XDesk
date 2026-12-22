package signaling

import (
	"fmt"
	"time"

	"xdesk/server/internal/store"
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

func (h *Hub) logControllerDisconnect(p *peer, reason string) {
	if p.role != "controller" || p.activeTargetID == "" || p.activeSince.IsZero() {
		return
	}
	dur := formatAuditDuration(time.Since(p.activeSince))
	detail := reason + " · 耗时 " + dur
	if p.activeMode != "" {
		detail = reason + " (" + p.activeMode + ") · 耗时 " + dur
	}
	_ = h.store.AddAuditLog(store.AuditLog{
		UserID:       p.userID,
		DeviceID:     p.activeTargetID,
		DeviceName:   p.activeTargetName,
		SourceDevice: p.sourceDevice,
		Action:       "session.disconnect",
		RemoteIP:     p.remoteIP,
		Detail:       detail,
	})
	p.activeTargetID = ""
	p.activeTargetName = ""
	p.activeMode = ""
	p.activeSince = time.Time{}
	p.lastAuditSessID = ""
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
