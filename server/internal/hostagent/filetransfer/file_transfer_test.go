package filetransfer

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
		if err := receiver.start("transfer", name, dir, fsChunkBytes+10, 1, fsChunkBytes, sha); err == nil || err.Error() != "file_resume_unavailable" {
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

func TestRejectMissingOrCorruptChecksums(t *testing.T) {
	dir := t.TempDir()
	sha := strings.Repeat("a", 64)
	var receiver fileReceiver
	defer receiver.close()
	if err := receiver.start("bad", "bad.bin", dir, 1, 1, 0, ""); err == nil {
		t.Fatal("accepted missing checksum")
	}
	if err := receiver.start("bad", "bad.bin", dir, 1, 1, 0, sha); err != nil {
		t.Fatal(err)
	}
	if done, _, err := receiver.addChunk("bad", 0, []byte{1}); !done || err == nil {
		t.Fatal("accepted corrupt upload")
	}
}
