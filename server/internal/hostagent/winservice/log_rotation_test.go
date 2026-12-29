package winservice

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServiceLogRotationFallsBackAndPrunesTimestampedBackups(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "service.log")
	old := name + ".old"
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(old)
	write(name)
	now := time.Date(2026, 12, 28, 20, 0, 0, 0, time.UTC)
	for i := 1; i <= serviceLogArchiveLimit; i++ {
		write(name + "." + now.Add(-time.Duration(i)*time.Minute).Format(serviceLogArchiveTime) + ".old")
	}
	rename := func(src, dst string) error {
		if dst == old {
			return errors.New("backup is in use")
		}
		return os.Rename(src, dst)
	}
	if err := rotateServiceLog(name, now, rename); err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(name + ".*.old")
	if err != nil || len(matches) != serviceLogArchiveLimit {
		t.Fatalf("archive count=%d err=%v", len(matches), err)
	}
	if _, err := os.Stat(name + "." + now.Format(serviceLogArchiveTime) + ".old"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatalf("active log was left in place: %v", err)
	}
}

func TestServiceLogRotationReportsLockedSource(t *testing.T) {
	name := filepath.Join(t.TempDir(), "service.log")
	busy := errors.New("source is in use")
	calls := 0
	err := rotateServiceLog(name, time.Now(), func(string, string) error {
		calls++
		return busy
	})
	if !errors.Is(err, busy) || calls != 2 {
		t.Fatalf("got err=%v calls=%d", err, calls)
	}
}
