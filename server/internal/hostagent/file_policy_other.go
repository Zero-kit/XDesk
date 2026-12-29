//go:build !windows

package hostagent

func serviceFileClipboardBlocked() bool { return false }

func windowsServiceWorker() bool { return false }
