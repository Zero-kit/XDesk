package messages

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"xdesk/server/internal/product"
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

func TestFileLimitMessages(t *testing.T) {
	limit := strconv.Itoa(product.MaxTransferFileMB)
	for _, code := range []string{"file_invalid_size", "file_too_large", "zip_too_large"} {
		packet := map[string]any{"error": code}
		if _, err := Marshal(packet); err != nil {
			t.Fatal(err)
		}
		args, _ := packet["error_args"].([]string)
		if !strings.Contains(packet["error"].(string), limit+" MB") || !strings.Contains(Text(code, args, "", true), limit+" MB") {
			t.Fatalf("missing transfer limit: %v", packet)
		}
	}
}
