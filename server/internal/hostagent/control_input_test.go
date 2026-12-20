package hostagent

import (
	"strings"
	"testing"
)

func TestSanitizeTypeText(t *testing.T) {
	if got := sanitizeTypeText(""); got != "" {
		t.Fatalf("expected empty string, got %q", got)
	}
	if got := sanitizeTypeText("a\r\nb\rc\x00d\t中文🚀"); got != "a\nb\ncd\t中文🚀" {
		t.Fatalf("unexpected sanitized output: %q", got)
	}
	long := strings.Repeat("x", maxInjectTextRunes+50)
	if got := sanitizeTypeText(long); len([]rune(got)) != maxInjectTextRunes {
		t.Fatalf("expected rune cap %d, got %d", maxInjectTextRunes, len([]rune(got)))
	}
}
