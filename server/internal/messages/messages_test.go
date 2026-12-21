package messages

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode"
)

func TestBilingualMessages(t *testing.T) {
	for code, labels := range catalog {
		if labels[0] == "" || labels[1] == "" || strings.IndexFunc(labels[1], func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0 {
			t.Errorf("missing translation for %s", code)
		}
		for _, arg := range []string{"{0}", "{1}"} {
			if strings.Count(labels[0], arg) != strings.Count(labels[1], arg) {
				t.Errorf("bad argument %s for %s", arg, code)
			}
		}
	}
}
func TestControlMessage(t *testing.T) {
	for _, field := range []string{"error", "message"} {
		b, err := Marshal(map[string]any{field: "app_requested", field + "_args": []string{"测试 {0} $1"}})
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err := json.Unmarshal(b, &result); err != nil {
			t.Fatal(err)
		}
		if result[field] != "已发送启动请求 · 测试 {0} $1" || result[field+"_code"] != "app_requested" {
			t.Fatal(result)
		}
		if Text("app_requested", []string{"测试 {0} $1"}, "", true) != "Launch requested · 测试 {0} $1" {
			t.Fatal("invalid parameter substitution")
		}
	}
	if Text("unknown", nil, "fallback", true) != "fallback" {
		t.Fatal("unknown code")
	}
}
