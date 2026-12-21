package viewer

import (
	"os/exec"
	"strings"
	"testing"
	"unicode"
)

func TestFileManagerLanguages(t *testing.T) {
	for _, en := range []bool{false, true} {
		page := renderFileManager(en)
		if strings.Contains(page, "{{.") || !strings.Contains(page, "${entry.name}") {
			t.Fatal("unresolved template or lost file name")
		}
		if en {
			if !strings.Contains(page, `lang="en-US"`) || !strings.Contains(page, "Rename remote folder") || strings.IndexFunc(page, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0 {
				t.Fatal("incomplete English file manager")
			}
		} else if !strings.Contains(page, `lang="zh-CN"`) || !strings.Contains(page, "重命名远端文件夹") {
			t.Fatal("incomplete Chinese file manager")
		}
		if node, err := exec.LookPath("node"); err == nil {
			_, script, _ := strings.Cut(page, "<script>")
			script, _, _ = strings.Cut(script, "</script>")
			if !strings.Contains(script, "openDeleteModal") {
				t.Fatal("missing file manager script")
			}
			cmd := exec.Command(node, "--check")
			cmd.Stdin = strings.NewReader(script)
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("invalid script: %s", b)
			}
		}
	}
}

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
