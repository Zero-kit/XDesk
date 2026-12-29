package messages

import (
	"encoding/json"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"sync"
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
		if result[field] != nil || result[field+"_code"] != "app_requested" {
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
		packet := map[string]any{"error": code, "error_args": []string{"original"}}
		encoded, err := Marshal(packet)
		if err != nil {
			t.Fatal(err)
		}
		var result Fields
		if err := json.Unmarshal(encoded, &result); err != nil {
			t.Fatal(err)
		}
		if result.ErrorCode != code || !strings.Contains(Text(code, result.ErrorArgs, "", true), limit+" MB") {
			t.Fatalf("missing transfer limit: %s", encoded)
		}
		if packet["error"] != code || packet["error_code"] != nil || packet["error_args"].([]string)[0] != "original" {
			t.Fatalf("Marshal modified caller's packet: %v", packet)
		}
	}
}

func TestMarshalSharedPacket(t *testing.T) {
	packet := map[string]any{"error": "file_too_large", "message": "app_requested", "message_args": []string{"App"}}
	original := maps.Clone(packet)
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			for range 10 {
				if _, err := Marshal(packet); err != nil {
					t.Error(err)
				}
			}
		})
	}
	workers.Wait()
	if !reflect.DeepEqual(packet, original) {
		t.Fatalf("Marshal modified shared packet: %v", packet)
	}
}

func TestPreferEnglish(t *testing.T) {
	for header, want := range map[string]bool{
		"": false, "*": false, "zh": false, "ZH-Hant-TW": false, "fr-CA": true,
		"en-US;q=0.5, zh-CN;q=0.9": false, "zh;q=0.4,en;q=0.9": true,
		"en;q=0,zh;q=0": false, "zh;q=0.5,en": true, "zh,en;q=1.000": false,
		"en;q=0.5,zh;q=0.5": true, "en;q=NaN,zh": false, "zh;q=2,en": true,
		"!bad, zh": false, "EN;q=0.10,zh;q=0.15": false,
	} {
		if got := PreferEnglish(header); got != want {
			t.Errorf("PreferEnglish(%q) = %v, want %v", header, got, want)
		}
	}
}
