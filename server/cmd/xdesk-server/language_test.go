package main

import (
	"net/http/httptest"
	"testing"
	"xdesk/server/internal/store"
)

func TestLocalizedAudit(t *testing.T) {
	logs := []store.AuditLog{{Detail: "主动断开远程连接 (WS 中转) · 耗时 2 分 3 秒", SourceDevice: "文件管理", DeviceName: "远程终端"}}
	for _, lang := range []string{"zh-CN", "en-US", "zh-Hant", "fr-FR", ""} {
		r := httptest.NewRequest("GET", "/api/audit-logs", nil)
		r.Header.Set("Accept-Language", lang)
		got := localizedAudit(logs, wantsEnglish(r))[0]
		if lang == "en-US" || lang == "fr-FR" {
			if got.Detail != "Disconnected by client (WS relay) · Duration 2 min 3 s" {
				t.Fatal(got.Detail)
			}
		} else if got.Detail != "主动断开远程连接 (WS 中转) · 耗时 2 分 3 秒" {
			t.Fatal(got.Detail)
		}
		if got.DeviceName != "远程终端" || got.SourceDevice != "文件管理" {
			t.Fatal("translated user data")
		}
	}
}
func TestProbeDiagnostic(t *testing.T) {
	for _, english := range []bool{true, false} {
		code, label := probeDiagnostic("turn_unexpected:0x0201", english)
		if code != "turn_unexpected" || english && label != "Unexpected TURN response 0x0201" || !english && label != "非预期 TURN 响应 0x0201" {
			t.Fatal(code, label)
		}
	}
}
