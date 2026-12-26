package viewer

import "runtime"

var nativeClipboardImages = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

const (
	clipOff uint32 = iota
	clipText
	clipRich
)

func parseClipboardMode(mode string) uint32 {
	switch mode {
	case "text_only":
		return clipText
	case "text_image":
		return clipRich
	default:
		return clipOff
	}
}

// The candidate must not read the user's clipboard until it is promoted.
func (s *Session) effectiveClipboard() uint32 {
	if s.viewOnly.Load() || s.hidden.Load() || s.routed() != s || (s.candidateFor != "" && !s.promotedDirect.Load()) {
		return clipOff
	}
	return s.clipboardMode.Load()
}

func (s *Session) clipboardImages() bool {
	return nativeClipboardImages && s.effectiveClipboard() == clipRich
}

func (s *Session) clipboardPreference() string {
	if s.effectiveClipboard() == clipOff {
		return "off"
	}
	if s.clipboardImages() {
		return "text_image"
	}
	return "text_only"
}

func (s *Session) sendClipboardPreference() {
	if !s.clipboardImages() {
		s.clipImgAsm.Reset()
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
	next := parseClipboardMode(mode)
	if s.clipboardMode.Swap(next) == next {
		return
	}
	if next != clipRich {
		s.stopFileClipboard()
	}
	s.sendClipboardPreference()
	s.updateFileClipboard()
}
