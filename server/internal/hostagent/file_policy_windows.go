package hostagent

import (
	"xdesk/server/internal/hostagent/consoleuser"
	"xdesk/server/internal/hostagent/winservice"
)

// Delayed clipboard rendering runs on independent callbacks which do not
// inherit a per-request thread token. Do not start that link in a service.
func serviceFileClipboardBlocked() bool {
	return windowsServiceWorker() || consoleuser.PrivilegedProcess()
}

func windowsServiceWorker() bool { return winservice.WorkerMode() }
