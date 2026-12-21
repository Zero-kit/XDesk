package viewer

import (
	"strings"
	"testing"
)

func TestHostStatusLanguage(t *testing.T) {
	defer english.Store(english.Load())
	var status string
	s := NewSession(Config{}, Callbacks{OnStatus: func(text string) { status = text }})
	for _, tc := range []struct{ lang, code, want string }{
		{"en-US", "capture_stopped", "Video capture stopped."},
		{"zh-CN", "capture_stopped", "视频采集已停止"},
		{"en-US", "unknown", "legacy"},
		{"zh-CN", "", "legacy"},
	} {
		SetLanguage(tc.lang)
		status = ""
		s.handleControlText([]byte(`{"type":"host.status","status":"error","error":"legacy","error_code":"` + tc.code + `"}`))
		if !strings.Contains(status, tc.want) {
			t.Errorf("%s %s: %q", tc.lang, tc.code, status)
		}
	}
}
