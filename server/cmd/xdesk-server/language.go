package main

import (
	"net/http"
	"strings"

	"xdesk/server/internal/messages"
	"xdesk/server/internal/store"
)

func wantsEnglish(r *http.Request) bool {
	return messages.PreferEnglish(r.Header.Get("Accept-Language"))
}

// Only translate server-authored descriptions on the response copy. Keep
// stored events, user-provided device names and search/export data intact.
var auditEnglish = strings.NewReplacer(
	"更新设备名称/分组/备注或被控配置", "Updated device or remote access settings",
	"移除设备", "Removed device",
	"WoL 唤醒包已发送", "Wake-on-LAN packet sent",
	"远程触发客户端更新", "Requested client update",
	"远程重启设备", "Requested device restart",
	"远程关闭设备", "Requested device shutdown",
	"账号密码校验失败", "Incorrect username or password",
	"账号登录成功", "Signed in",
	"修改账号密码并注销其他会话", "Changed password and revoked other sessions",
	"强制下线登录会话", "Revoked session",
	"已请求启动授权应用", "Requested launch of an authorized app",
	"应用启动失败", "App launch failed",
	"已打开远程终端（普通用户）", "Opened remote terminal as a standard user",
	"远程终端已退出", "Remote terminal exited",
	"远程终端启动失败", "Remote terminal failed to start",
	"被控端拒绝远程终端", "Host denied terminal access",
	"被控端拒绝文件管理", "Host denied file access",
	"文件上传已保存到被控端", "Uploaded file saved on host",
	"文件上传失败", "File upload failed",
	"被控端已发送全部文件数据", "Host sent all file data",
	"文件下载失败", "File download failed",
	"文件下载已中断", "File download interrupted",
	"文件删除操作成功", "File deletion succeeded",
	"文件删除失败", "File deletion failed",
	"文件重命名成功", "File renamed",
	"文件重命名失败", "File rename failed",
	"已切换到文件管理", "Switched to file manager",
	"已切换到远程终端", "Switched to remote terminal",
	"远程连接已断开", "Disconnected",
	"主动断开远程连接", "Disconnected by client",
	"切换目标断开", "Disconnected to switch devices",
	"发起远程桌面连接", "Started remote desktop connection",
	"打开设备工作台", "Opened workspace",
	"发起独立文件管理连接", "Started file manager session",
	"发起远程终端连接", "Started terminal session",
	"QUIC 直连", "Direct QUIC",
	"WS 中转", "WS relay",
	"多屏与启动器", "Displays and launcher",
	"文件管理", "File manager",
	"远程终端", "Remote terminal",
	"耗时 ", "Duration ",
	" 小时", " h", " 分钟", " min", " 分", " min", " 秒", " s",
)

func localizedAudit(logs []store.AuditLog, english bool) []store.AuditLog {
	if !english {
		return logs
	}
	copyLogs := make([]store.AuditLog, len(logs))
	copy(copyLogs, logs)
	for i := range copyLogs {
		copyLogs[i].Detail = auditEnglish.Replace(copyLogs[i].Detail)
	}
	return copyLogs
}

func probeDiagnostic(raw string, english bool) (string, string) {
	if raw == "" {
		return "", ""
	}
	code, arg, _ := strings.Cut(raw, ":")
	labels, ok := map[string][2]string{
		"stun_timeout":    {"STUN 请求超时，请检查端口和防火墙", "STUN timed out. Check ports and firewall rules."},
		"turn_timeout":    {"TURN 请求超时，请检查端口和防火墙", "TURN timed out. Check ports and firewall rules."},
		"stun_address":    {"STUN 地址或传输协议无效", "Invalid STUN address or transport."},
		"turn_address":    {"TURN 地址或传输协议无效", "Invalid TURN address or transport."},
		"stun_connect":    {"无法连接 STUN 服务", "Could not connect to STUN."},
		"turn_connect":    {"无法连接 TURN 服务", "Could not connect to TURN."},
		"stun_failed":     {"STUN 绑定失败，请检查地址和端口", "STUN binding failed. Check the address and port."},
		"turn_failed":     {"TURN 分配失败，请检查凭证和中继端口", "TURN allocation failed. Check credentials and relay ports."},
		"stun_missing":    {"未配置 STUN 地址", "STUN address not configured"},
		"turn_missing":    {"未配置 TURN 地址", "TURN address not configured"},
		"stun_malformed":  {"STUN 回包格式异常", "Malformed STUN response"},
		"turn_malformed":  {"TURN 回包格式异常", "Malformed TURN response"},
		"stun_unexpected": {"非预期 STUN 响应 ", "Unexpected STUN response "},
		"turn_unexpected": {"非预期 TURN 响应 ", "Unexpected TURN response "},
	}[code]
	if !ok {
		return "network_error", raw
	}
	if english {
		return code, labels[1] + arg
	}
	return code, labels[0] + arg
}
