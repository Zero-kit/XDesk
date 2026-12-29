package clipboard

import "xdesk/server/internal/stream"

type ImageFields struct {
	Size   int    `json:"size"`
	Chunks int    `json:"chunks"`
	Index  int    `json:"index"`
	Data   string `json:"data"`
}

// Recheck the active route on every chunk, even after the initial offer.
func SendImage(png []byte, allowed func() bool, send func([]byte) bool) bool {
	return allowed() && stream.SendClipboardImage(png, "", func(data []byte) bool { return allowed() && send(data) })
}

func (s *State) ResetImage() { s.image.Reset() }

func (s *State) HandleImage(kind, id, hash string, fields ImageFields, allowed func() bool, receive func([]byte)) bool {
	if kind != "clipboard.image.start" && kind != "clipboard.image.chunk" {
		return false
	}
	s.mu.Lock()
	if s.Mode() != Rich || !allowed() {
		s.image.Reset()
		s.mu.Unlock()
		return true
	}
	if kind == "clipboard.image.start" {
		s.image.Start(id, hash, fields.Size, fields.Chunks)
		s.mu.Unlock()
		return true
	}
	png, _, done := s.image.Add(id, fields.Index, fields.Data)
	s.mu.Unlock()
	if done && receive != nil && s.Mode() == Rich && allowed() {
		receive(png)
	}
	return true
}
