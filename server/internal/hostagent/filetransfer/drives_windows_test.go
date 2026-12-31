package filetransfer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsNames(t *testing.T) {
	dir := t.TempDir()
	for in, want := range map[string]string{".env": ".env", "AUX .log": "_AUX .log", "COM¹.bin": "_COM¹.bin", "con.txt": "_con.txt", "LPT2. ": "_LPT2", "abc. .": "abc", "...": "xdesk_file", "foo.COM1": "foo.COM1", "NUL ": "_NUL", "CoM1.a.b": "_CoM1.a.b"} {
		got := sanitizeTransferFilename(in)
		t.Logf("%s => %s (original local=%v)", in, got, filepath.IsLocal(in))
		if got != want || !filepath.IsLocal(got) {
			t.Errorf("%q => %q", in, got)
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, got), []byte("test"), 0600); err != nil {
			t.Error(err)
		}
	}
}

func TestWindowsDrives(t *testing.T) {
	drives, err := listWindowsDrives()
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	volume := filepath.VolumeName(cwd)
	if len(volume) != 2 {
		t.Skip("working directory has no drive letter")
	}
	for _, drive := range drives {
		if drive.IsDir && strings.EqualFold(drive.Path, volume+"\\") {
			return
		}
	}
	t.Fatal("current drive missing")
}
