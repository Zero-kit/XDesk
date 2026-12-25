package viewer

import (
	"encoding/json"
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
		{"en-US", "unknown", "unknown"},
		{"zh-CN", "", "raw diagnostic"},
	} {
		SetLanguage(tc.lang)
		status = ""
		packet := map[string]string{"type": "host.status", "status": "error"}
		if tc.code != "" {
			packet["error_code"] = tc.code
		} else {
			packet["error"] = tc.want
		}
		raw, err := json.Marshal(packet)
		if err != nil {
			t.Fatal(err)
		}
		s.handleControlText(raw)
		if !strings.Contains(status, tc.want) {
			t.Errorf("%s %s: %q", tc.lang, tc.code, status)
		}
	}
}
