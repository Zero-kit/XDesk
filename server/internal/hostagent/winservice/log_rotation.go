package winservice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	serviceLogArchiveLimit = 3
	serviceLogArchiveTime  = "20060102T150405.000000000Z"
)

// The caller keeps the protected service log directory open while rotating.
func rotateServiceLog(name string, now time.Time, rename func(string, string) error) error {
	primaryErr := rename(name, name+".old")
	if primaryErr == nil {
		return nil
	}
	dir := filepath.Dir(name)
	prefix := filepath.Base(name) + "."
	entries, err := os.ReadDir(dir) // Name order is timestamp order.
	if err != nil {
		return errors.Join(primaryErr, err)
	}
	var backups []string
	for _, entry := range entries {
		stem, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		stamp, ok := strings.CutSuffix(stem, ".old")
		if !ok {
			continue
		}
		if _, err := time.Parse(serviceLogArchiveTime, stamp); err == nil {
			backups = append(backups, entry.Name())
		}
	}
	for _, backup := range backups[:max(0, len(backups)-serviceLogArchiveLimit+1)] {
		if err := os.Remove(filepath.Join(dir, backup)); err != nil {
			return errors.Join(primaryErr, err)
		}
	}
	alternate := name + "." + now.UTC().Format(serviceLogArchiveTime) + ".old"
	if err := rename(name, alternate); err != nil {
		return errors.Join(primaryErr, err)
	}
	// The default logger may be using this writer. Write diagnostics directly.
	fmt.Fprintf(os.Stderr, "[service] primary log archive unavailable, used %s: %v\n", filepath.Base(alternate), primaryErr)
	return nil
}
