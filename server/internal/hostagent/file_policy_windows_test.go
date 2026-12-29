package hostagent

import (
	"testing"

	"xdesk/server/internal/hostagent/winservice"
)

func TestServiceClipboardDisabled(t *testing.T) {
	previous := winservice.SetWorkerMode(true)
	defer winservice.SetWorkerMode(previous)
	if !serviceFileClipboardBlocked() {
		t.Fatal("service must not enable delayed file rendering")
	}
}
