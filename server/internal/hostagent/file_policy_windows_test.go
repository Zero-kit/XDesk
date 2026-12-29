package hostagent

import "testing"

func TestServiceClipboardDisabled(t *testing.T) {
	previous := serviceWorkerMode.Swap(true)
	defer serviceWorkerMode.Store(previous)
	if !serviceFileClipboardBlocked() {
		t.Fatal("service must not enable delayed file rendering")
	}
}
