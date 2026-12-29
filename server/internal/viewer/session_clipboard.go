package viewer

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"xdesk/server/internal/fileclipboard"
	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer/clipboard"
)

var nativeClipboardImages = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

func (s *Session) nativeClipboardLabels() []string {
	labels := []string{Localized("关闭", "Off"), Localized("仅文字", "Text only")}
	files := s.cfg.NativeFileClipboard && fileclipboard.Available()
	switch {
	case nativeClipboardImages && files:
		return append(labels, Localized("文字、图片和文件", "Text, images and files"))
	case nativeClipboardImages:
		return append(labels, Localized("文字和图片", "Text and images"))
	case files:
		return append(labels, Localized("文字和文件", "Text and files"))
	}
	return labels
}

// Menu choices apply to this session only. Recheck access after the picker
// closes in case the host switched to a view-only screen share.
func (s *Session) changeNativeClipboardMode(choice int) {
	if s == nil || s.ViewOnly() || s.fixedScreenShare() {
		return
	}
	switch choice {
	case int(clipboard.Off):
		s.SetClipboardMode("off")
	case int(clipboard.Text):
		s.SetClipboardMode("text_only")
	case int(clipboard.Rich):
		if nativeClipboardImages || s.cfg.NativeFileClipboard && fileclipboard.Available() {
			s.SetClipboardMode("text_image")
		}
	}
}

// The candidate must not read the user's clipboard until it is promoted.
func (s *Session) effectiveClipboard() uint32 {
	if s.closing.Load() || s.viewOnly.Load() || s.hidden.Load() || s.routed() != s || (s.candidateFor != "" && !s.promotedDirect.Load()) {
		return clipboard.Off
	}
	return s.clipboard.Mode()
}

func (s *Session) clipboardImages() bool {
	return nativeClipboardImages && s.effectiveClipboard() == clipboard.Rich
}

func (s *Session) clipboardPreference() string {
	return clipboard.Preference(s.effectiveClipboard(), nativeClipboardImages)
}

func (s *Session) sendClipboardPreference() {
	if !s.clipboardImages() {
		s.clipboard.ResetImage()
	}
	s.sendControlPacket(map[string]any{"type": "clipboard.prefs", "clipboard_mode": s.clipboardPreference()})
}

// SetClipboardMode also handles Android lifecycle changes. Serialize changes
// with view-only and route promotion, so an old preference cannot re-enable sync.
func (s *Session) SetClipboardMode(mode string) {
	if m := s.handover; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
	if active := s.routed(); active != s {
		active.SetClipboardMode(mode)
		return
	}
	s.inputPolicyMu.Lock()
	defer s.inputPolicyMu.Unlock()
	if s.clipboard.Set(clipboard.Parse(mode)) {
		s.sendClipboardPreference()
		s.updateFileClipboard()
	}
}

func (s *Session) SendClipboard(text string) bool {
	if active := s.routed(); active != s {
		return active.SendClipboard(text)
	}
	return s.effectiveClipboard() != clipboard.Off && clipboard.ValidText(text) && s.sendControlPacket(map[string]string{"type": "clipboard.text", "text": text})
}

func (s *Session) SendClipboardImage(png []byte) bool {
	if active := s.routed(); active != s {
		return active.SendClipboardImage(png)
	}
	return clipboard.SendImage(png, s.clipboardImages, func(data []byte) bool {
		return s.activeTransport().SendCtrlRaw(data, false)
	})
}

func (s *Session) updateFileClipboard() {
	if s.candidateFor != "" && !s.promotedDirect.Load() {
		return
	}
	if !s.cfg.NativeFileClipboard || s.ctx == nil || !fileclipboard.Available() {
		return
	}
	s.sendControlUnchecked(map[string]any{"type": fileclipboard.EnableType, "enabled": s.effectiveClipboard() == clipboard.Rich})
}

func (s *Session) fileClipboardAllowed() bool {
	return s.effectiveClipboard() == clipboard.Rich && s.cfg.NativeFileClipboard && s.ctx != nil && s.ctx.Err() == nil
}

func (s *Session) startFileClipboard() *stream.ClipboardLink {
	if !fileclipboard.Available() {
		return nil
	}
	a := s.attempt.Load()
	lastUpdate := time.Time{}
	return fileclipboard.Start(s.ctx, func(ctx context.Context, data []byte) bool {
		return ctx.Err() == nil && s.live(a) && s.effectiveClipboard() == clipboard.Rich && s.activeTransport().SendCtrlRaw(data, false)
	}, func(received, total int64) {
		if received == total {
			s.notifyTransientStatus(Localized("剪贴板文件已接收", "Clipboard files received"), 3*time.Second)
		} else if time.Since(lastUpdate) >= 500*time.Millisecond && s.cb.OnStatus != nil {
			lastUpdate = time.Now()
			s.cb.OnStatus(fmt.Sprintf(Localized("正在接收剪贴板文件 (%d%%)…", "Receiving clipboard files (%d%%)…"), received*100/total))
		}
	})
}
