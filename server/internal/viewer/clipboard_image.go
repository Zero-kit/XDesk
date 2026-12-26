package viewer

import "xdesk/server/internal/stream"

const viewerClipImgMaxBytes = stream.MaxClipboardImage

func (s *Session) SendClipboardImage(png []byte) bool {
	if active := s.routed(); active != s {
		return active.SendClipboardImage(png)
	}
	if !s.clipboardImages() {
		return false
	}
	return stream.SendClipboardImage(png, "", func(data []byte) bool {
		return s.clipboardImages() && s.activeTransport().SendCtrlRaw(data, false)
	})
}
