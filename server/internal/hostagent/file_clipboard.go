package hostagent

import (
	"context"
	"encoding/json"
	"strings"

	"xdesk/server/internal/fileclipboard"
)

func (ps *peerSession) stopFileClipboard() {
	ps.fileClipboardMu.Lock()
	link := ps.fileClipboard
	ps.fileClipboard = nil
	ps.fileClipboardMu.Unlock()
	if link != nil {
		link.Close()
	}
}

func (a *Agent) handleFileClipboard(ps *peerSession, kind string, data []byte) bool {
	if !strings.HasPrefix(kind, "clipboard.files.") {
		return false
	}
	if ps.assistance() || a.cfg.DisableFiles || serviceFileClipboardBlocked() || ps.headless || ps.standby.Load() || ps.probing.Load() || ps.rootCtx == nil || ps.rootCtx.Err() != nil {
		return true
	}
	switch kind {
	case fileclipboard.EnableType:
		var enable struct {
			Enabled bool `json:"enabled"`
		}
		if json.Unmarshal(data, &enable) != nil {
			return true
		}
		if !enable.Enabled {
			ps.stopFileClipboard()
			return true
		}
		if !fileclipboard.Available() {
			return true
		}
		ps.fileClipboardMu.Lock()
		if ps.fileClipboard == nil && ps.rootCtx.Err() == nil {
			ps.fileClipboard = fileclipboard.Start(ps.rootCtx, func(ctx context.Context, raw []byte) bool {
				return !ps.standby.Load() && ps.sendControl(ctx, raw, false, true)
			}, nil)
		}
		ps.fileClipboardMu.Unlock()
		a.sendCtrlJSON(ps, []byte(`{"type":"clipboard.files.ready"}`))
	default:
		ps.fileClipboardMu.Lock()
		link := ps.fileClipboard
		ps.fileClipboardMu.Unlock()
		if link != nil {
			link.Handle(kind, data)
		}
	}
	return true
}
