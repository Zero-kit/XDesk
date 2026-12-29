package viewer

import (
	"context"
	"fmt"
	"strings"
	"time"

	"xdesk/server/internal/fileclipboard"
)

func (s *Session) updateFileClipboard() {
	if s.candidateFor != "" && !s.promotedDirect.Load() {
		return
	}
	if !s.cfg.NativeFileClipboard || s.ctx == nil || !fileclipboard.Available() {
		return
	}
	s.sendControlUnchecked(map[string]any{"type": fileclipboard.EnableType, "enabled": s.effectiveClipboard() == clipRich})
}

func (s *Session) stopFileClipboard() {
	s.fileClipboardMu.Lock()
	link := s.fileClipboard
	s.fileClipboard = nil
	s.fileClipboardMu.Unlock()
	if link != nil {
		link.Close()
	}
}

func (s *Session) handleFileClipboard(kind string, raw []byte) bool {
	if !strings.HasPrefix(kind, "clipboard.files.") {
		return false
	}
	if s.effectiveClipboard() != clipRich || !s.cfg.NativeFileClipboard || s.ctx == nil || s.ctx.Err() != nil {
		return true
	}
	s.fileClipboardMu.Lock()
	if kind == fileclipboard.ReadyType && !s.closing.Load() && s.fileClipboard == nil && fileclipboard.Available() {
		a := s.attempt.Load()
		lastUpdate := time.Time{}
		s.fileClipboard = fileclipboard.Start(s.ctx, func(ctx context.Context, data []byte) bool {
			return ctx.Err() == nil && s.live(a) && s.effectiveClipboard() == clipRich && s.activeTransport().SendCtrlRaw(data, false)
		}, func(received, total int64) {
			if received == total {
				s.notifyTransientStatus(Localized("剪贴板文件已接收", "Clipboard files received"), 3*time.Second)
			} else if time.Since(lastUpdate) >= 500*time.Millisecond && s.cb.OnStatus != nil {
				lastUpdate = time.Now()
				s.cb.OnStatus(fmt.Sprintf(Localized("正在接收剪贴板文件 (%d%%)…", "Receiving clipboard files (%d%%)…"), received*100/total))
			}
		})
	}
	link := s.fileClipboard
	s.fileClipboardMu.Unlock()
	if link != nil {
		link.Handle(kind, raw)
	}
	return true
}
