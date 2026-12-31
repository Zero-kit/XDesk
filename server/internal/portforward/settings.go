package portforward

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
)

type configFile struct {
	Revision      uint64   `json:"port_forward_revision"`
	RemoteAllowed bool     `json:"allow_remote_control"`
	Settings      Settings `json:"port_forward"`
}

type appliedSettings struct {
	configFile
	PID   int    `json:"pid"`
	Error string `json:"error,omitempty"`
}

func WatchSettings(ctx context.Context, path string) *Host {
	h := NewHost(Policy{})
	// Subscribe before the first read. The desktop replaces the file by rename.
	watchedPath := filepath.Clean(path)
	dir := filepath.Dir(path)
	var events <-chan fsnotify.Event
	var failures <-chan error
	watcher, err := fsnotify.NewWatcher()
	if err == nil {
		if watcher.Add(dir) == nil {
			events, failures = watcher.Events, watcher.Errors
		} else {
			watcher.Close()
		}
	}
	var previous configFile
	var previousError string
	applied := false
	update := func() {
		conf := configFile{Settings: Settings{Addresses: "lan"}}
		data, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(data, &conf)
		}
		var policy Policy
		if err == nil && conf.Settings.Enabled {
			policy, err = Compile(conf.Settings)
		}
		failure := ""
		if err != nil {
			failure = err.Error()
			policy = Policy{}
		}
		if !applied || previous != conf || previousError != failure {
			h.Apply(policy, conf.RemoteAllowed)
			status := appliedSettings{configFile: conf, PID: os.Getpid(), Error: failure}
			data, _ := json.Marshal(status)
			// Retry the acknowledgement on the next poll if the config
			// directory is temporarily unavailable.
			applied = writeFile(path+".port-forward-applied", data) == nil
			previous, previousError = conf, failure
		}
	}
	update()
	go func() {
		stopWatching := func() {
			if events != nil {
				events, failures = nil, nil
				watcher.Close()
			}
		}
		defer stopWatching()
		interval := func() time.Duration {
			// Only slow down when nothing can be forwarded. Keep the original
			// revocation bound even on filesystems that lose notifications.
			if events != nil && applied && previousError == "" &&
				(!previous.RemoteAllowed || !previous.Settings.Enabled) {
				return 2 * time.Second
			}
			return 250 * time.Millisecond
		}
		timer := time.NewTimer(interval())
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				h.Apply(Policy{}, false)
				return
			case event, ok := <-events:
				if !ok || (event.Name == dir && event.Has(fsnotify.Remove|fsnotify.Rename)) {
					stopWatching()
				} else if event.Name != watchedPath {
					continue
				}
			case _, ok := <-failures:
				if !ok {
					stopWatching()
				}
			case <-timer.C:
			}
			update()
			timer.Reset(interval())
		}
	}()
	return h
}

func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".port-forward-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
