package viewer

import (
	"os"
	"strings"
	"sync/atomic"
)

// A viewer process serves one session. The launcher passes the resolved UI
// language independently of the remote host's settings.
var english atomic.Bool

func init() { SetLanguage(os.Getenv("XDESK_LANGUAGE")) }

// SetLanguage updates the in-process mobile viewer.
func SetLanguage(tag string) { english.Store(strings.HasPrefix(strings.ToLower(tag), "en")) }

// English reports the active language for mobile control messages.
func English() bool { return english.Load() }

func Localized(zh, en string) string {
	if English() {
		return en
	}
	return zh
}

// Older hosts only provided a diagnostic string in host.status.
func legacyCodecFallback(detail string) bool {
	return strings.Contains(detail, "跳过")
}
