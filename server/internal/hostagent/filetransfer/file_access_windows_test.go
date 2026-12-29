package filetransfer

import (
	"errors"
	"testing"

	"xdesk/server/internal/hostagent/consoleuser"
)

func TestServiceWithoutWTSAccessRefusesFileSystem(t *testing.T) {
	if consoleuser.PrivilegedProcess() {
		t.Skip("ordinary Windows process required to simulate unavailable WTS user")
	}
	scope, err := acquireFileScope(true)
	defer scope.close()
	if !errors.Is(err, errNoFileUser) || scope.home != "" {
		t.Fatalf("missing WTS token did not block service files: %v", err)
	}
}
