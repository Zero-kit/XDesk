package input

import (
	"strings"
	"testing"
)

func TestSanitizeTypeText(t *testing.T) {
	if got := SanitizeText(""); got != "" {
		t.Fatalf("expected empty string, got %q", got)
	}
	if got := SanitizeText("a\r\nb\rc\x00d\t中文🚀"); got != "a\nb\ncd\t中文🚀" {
		t.Fatalf("unexpected sanitized output: %q", got)
	}
	long := strings.Repeat("x", MaxTextRunes+50)
	if got := SanitizeText(long); len([]rune(got)) != MaxTextRunes {
		t.Fatalf("expected rune cap %d, got %d", MaxTextRunes, len([]rune(got)))
	}
}
