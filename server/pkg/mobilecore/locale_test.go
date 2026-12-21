package mobilecore

import (
	"testing"
	"xdesk/server/internal/viewer"
)

func TestControlMessageLanguages(t *testing.T) {
	if viewer.English() {
		defer SetLanguage("en")
	} else {
		defer SetLanguage("zh")
	}
	for lang, want := range map[string]string{"en-US": "Wireless display connected · 800 × 600", "zh-CN": "已连接无线副屏 · 800 × 600"} {
		SetLanguage(lang)
		if got := ControlMessage("extend_ready", `["800","600"]`, "legacy"); got != want {
			t.Errorf("%s: %q", lang, got)
		}
		for _, bad := range []string{"", "invalid", `["800"]`} {
			if got := ControlMessage("extend_ready", bad, "legacy"); got != "legacy" {
				t.Errorf("missing arguments: %q", got)
			}
		}
	}
}
