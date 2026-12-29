package hostagent

import (
	"encoding/json"
	"os"
	"runtime"
)

func (a *Agent) toolDenied(mode string) string {
	switch mode {
	case "terminal":
		if !a.cfg.AllowTerminal {
			return "terminal_disabled"
		}
		if runtime.GOOS != "windows" && os.Geteuid() == 0 {
			return "terminal_root"
		}
	case "files":
		if a.cfg.DisableFiles {
			return "files_disabled"
		}
	}
	return ""
}

func (a *Agent) permits(ps *peerSession, kind string) bool {
	if ps.assistance() {
		return !ps.headless && assistanceControl(kind)
	}
	switch kind {
	case "pty.open", "pty.input", "pty.resize", "pty.close":
		return ps.headless && ps.toolMode == "terminal" && a.toolDenied("terminal") == ""
	case "file.probe", "file.start", "file.cancel", "file.chunk", "fs.list", "fs.get", "fs.get.cancel", "fs.get.rate", "fs.mkdir", "fs.delete", "fs.rename":
		return !a.cfg.DisableFiles && (!ps.headless || ps.toolMode == "files")
	case "clipboard.files.offer", "clipboard.files.request":
		return !a.cfg.DisableFiles && !ps.headless
	case "workspace.list", "app.start":
		return ps.headless && ps.toolMode == "workspace"
	case "tool.active":
		return ps.headless
	case "relay.ping":
		return true
	default:
		return !ps.headless
	}
}

func (a *Agent) auditTool(ps *peerSession, event string) {
	if ps.recoveryID == "" {
		return
	}
	payload, _ := json.Marshal(event)
	a.sendWS(signalingEnvelope{Type: "tool.audit", SessionID: ps.recoveryID, Payload: payload})
}
