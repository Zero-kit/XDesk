package portforward

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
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
	var previous configFile
	var previousError string
	applied := false
	update := func() {
		conf := configFile{Settings: Settings{Enabled: true, Addresses: "lan"}}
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
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				h.Apply(Policy{}, false)
				return
			case <-ticker.C:
				update()
			}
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
