package hostagent

import "xdesk/server/internal/hostagent/consoleuser"

// Delayed clipboard rendering runs on independent callbacks which do not
// inherit a per-request thread token. Do not start that link in a service.
func serviceFileClipboardBlocked() bool {
	return serviceWorkerMode.Load() || consoleuser.PrivilegedProcess()
}

func windowsServiceWorker() bool { return serviceWorkerMode.Load() }
