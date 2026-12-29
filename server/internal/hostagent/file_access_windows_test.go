package hostagent

import (
	"errors"
	"testing"
)

func TestServiceWithoutWTSAccessRefusesFileSystem(t *testing.T) {
	if privilegedFileProcess() {
		t.Skip("ordinary Windows process required to simulate unavailable WTS user")
	}
	previous := serviceWorkerMode.Swap(true)
	defer serviceWorkerMode.Store(previous)
	scope, err := acquireFileScope()
	defer scope.close()
	if !errors.Is(err, errNoFileUser) || scope.home != "" || !serviceFileClipboardBlocked() {
		t.Fatalf("missing WTS token did not block service files: %v", err)
	}
}
