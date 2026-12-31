// Package hostlang selects messages for the local host and its service helpers.
package hostlang

import (
	"os"
	"strings"
)

// Locale normalizes both launcher tags and legacy service settings.
func Locale(tag string) string {
	if strings.EqualFold(tag, "en-US") || strings.EqualFold(tag, "en") {
		return "en-US"
	}
	return "zh-CN"
}

// Text uses the launcher's language for local messages. Remote control
// replies use codes so each connected client chooses its own language.
func Text(zh, en string) string {
	if Locale(os.Getenv("XDESK_LANGUAGE")) == "en-US" {
		return en
	}
	return zh
}
