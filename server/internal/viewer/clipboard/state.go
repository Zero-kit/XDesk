// Package clipboard owns one route's preference and pending clipboard transfers.
package clipboard

import (
	"strings"
	"sync"
	"sync/atomic"

	"xdesk/server/internal/fileclipboard"
	"xdesk/server/internal/stream"
)

const (
	Off uint32 = iota
	Text
	Rich
)

func Parse(mode string) uint32 {
	switch mode {
	case "text_only":
		return Text
	case "text_image":
		return Rich
	default:
		return Off
	}
}

// Files and images share a picker row but negotiate separate wire capabilities.
func Preference(mode uint32, images bool) string {
	switch mode {
	case Rich:
		if images {
			return "text_image"
		}
		fallthrough
	case Text:
		return "text_only"
	default:
		return "off"
	}
}

type State struct {
	mode  atomic.Uint32
	mu    sync.Mutex
	image stream.ClipboardImageAssembler
	link  *stream.ClipboardLink
}

func (s *State) Mode() uint32 { return s.mode.Load() }

func (s *State) Set(mode uint32) bool {
	if mode > Rich {
		mode = Off
	}
	if s.mode.Swap(mode) == mode {
		return false
	}
	if mode != Rich {
		s.Reset()
	}
	return true
}

func (s *State) Reset() {
	s.mu.Lock()
	s.image.Reset()
	link := s.link
	s.link = nil
	s.mu.Unlock()
	if link != nil {
		link.Close()
	}
}

func (s *State) FilesBusy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.link != nil && s.link.Busy()
}

// Check permission under the link lock. A delayed ready message must not
// recreate a link after a view-only transition, close or route switch.
func (s *State) HandleFile(kind string, raw []byte, allowed func() bool, start func() *stream.ClipboardLink) bool {
	if !strings.HasPrefix(kind, "clipboard.files.") {
		return false
	}
	s.mu.Lock()
	if s.Mode() != Rich || !allowed() {
		s.mu.Unlock()
		return true
	}
	if kind == fileclipboard.ReadyType && s.link == nil {
		s.link = start()
	}
	link := s.link
	s.mu.Unlock()
	if link != nil {
		link.Handle(kind, raw)
	}
	return true
}

func ValidText(text string) bool { return text != "" && !strings.ContainsRune(text, 0) }
