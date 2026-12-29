package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"sync"

	"xdesk/server/internal/store"
)

// Docker builds have no .git directory. Release images inject the source revision.
var revision string

var buildDigest = sync.OnceValue(func() string {
	path, err := os.Executable()
	if err != nil {
		return "unknown"
	}
	file, err := os.Open(path)
	if err != nil {
		return "unknown"
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(digest.Sum(nil))
})

func sourceRevision() string {
	if revision != "" {
		return revision
	}
	var commit, suffix string
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				commit = setting.Value
			case "vcs.modified":
				if setting.Value == "true" {
					suffix = "-dirty"
				}
			}
		}
	}
	if commit == "" {
		return "unknown"
	}
	return commit + suffix
}

func buildDescription() string {
	return fmt.Sprintf("xdesk-server %s revision=%s sha256=%s schema=%d", Version, sourceRevision(), buildDigest(), store.SchemaVersion())
}
