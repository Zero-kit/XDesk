//go:build !windows

package hostagent

func acquireFileScope() (fileScope, error) { return fileScope{}, nil }
func serviceFileClipboardBlocked() bool    { return false }

func windowsServiceWorker() bool { return false }
