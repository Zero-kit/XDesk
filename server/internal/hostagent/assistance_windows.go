package hostagent

import (
	"context"
	"strings"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/hostagent/consent"
	"xdesk/server/internal/hostagent/consoleuser"
)

// A SYSTEM worker can follow the secure desktop. Assistance must stay in
// the interactive user's ordinary desktop and must never inherit that power.
func supportsAssistance() bool {
	return !serviceWorkerMode.Load() && !consoleuser.PrivilegedProcess() && !windows.GetCurrentProcessToken().IsElevated()
}

func confirmAssistance(ctx context.Context) bool {
	return supportsAssistance() && strings.EqualFold(activeInputDesktopName(), "Default") &&
		consent.PromptAssistance(ctx) && strings.EqualFold(activeInputDesktopName(), "Default")
}
