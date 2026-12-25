package hostagent

import (
	"os"
	"strings"
	"testing"
)

func TestUploadResumeRejectsMissingOrShortPartial(t *testing.T) {
	dir := t.TempDir()
	const name = "transfer.bin"
	sha := strings.Repeat("a", 64)
	var receiver fileReceiver

	checkRejected := func() {
		t.Helper()
		if err := receiver.start("transfer", name, dir, 10, 1, 4, sha); err == nil || err.Error() != "file_resume_unavailable" {
			t.Fatalf("expected resume error, got %v", err)
		}
	}
	checkRejected()
	partial := resumablePartPath(dir, name, sha)
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Fatalf("missing partial was unexpectedly created: %v", err)
	}
	if err := os.WriteFile(partial, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	checkRejected()
	data, err := os.ReadFile(partial)
	if err != nil || string(data) != "abc" {
		t.Fatalf("resume changed the retained data: %q %v", data, err)
	}
}
