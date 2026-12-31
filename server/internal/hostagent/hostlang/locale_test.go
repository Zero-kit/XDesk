package hostlang

import "testing"

func TestLauncherLanguage(t *testing.T) {
	for tag, want := range map[string]string{"en": "en-US", "en-US": "en-US", "EN-us": "en-US", "zh": "zh-CN", "zh-CN": "zh-CN", "": "zh-CN"} {
		t.Setenv("XDESK_LANGUAGE", tag)
		if Locale(tag) != want || Text("zh-CN", "en-US") != want {
			t.Errorf("unexpected locale for %q", tag)
		}
	}
}
