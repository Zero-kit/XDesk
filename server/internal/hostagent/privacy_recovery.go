package hostagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"sync"
	"time"
)

type privacyUndo struct {
	Kind   string
	Target string
	Value  string
	Clear  bool
}

func (u privacyUndo) key() [2]string { return [2]string{u.Kind, u.Target} }

type privacyRecoveryState struct {
	sync.Mutex
	startMu sync.Mutex
	enabled bool
	input   io.WriteCloser
	records map[[2]string]privacyUndo
}

var privacyRecovery privacyRecoveryState

func EnablePrivacyRecovery() {
	privacyRecovery.Lock()
	privacyRecovery.enabled = true
	privacyRecovery.Unlock()
}

// Register the original state before changing it. The helper owns a copy
// even if the host exits without running its deferred cleanup.
func recordPrivacyUndo(undo privacyUndo) error {
	return privacyRecovery.record(undo, startPrivacyRecovery)
}

func (r *privacyRecoveryState) record(undo privacyUndo, start func() (io.WriteCloser, error)) error {
	r.Lock()
	if !r.enabled {
		r.Unlock()
		return nil
	}
	if r.input != nil {
		defer r.Unlock()
		return r.writeUndo(undo)
	}
	r.Unlock()

	// A previous worker may still hold the interprocess lock while it
	// restores outputs. Local cleanup can remove obsolete undo entries
	// during the handshake.
	r.startMu.Lock()
	defer r.startMu.Unlock()
	r.Lock()
	if r.input == nil {
		r.Unlock()
		pipe, err := start()
		if err != nil {
			return err
		}
		r.Lock()
		encoder := json.NewEncoder(pipe)
		for _, pending := range r.records {
			if err := encoder.Encode(pending); err != nil {
				_ = pipe.Close()
				r.Unlock()
				return err
			}
		}
		r.input = pipe
	}
	defer r.Unlock()
	return r.writeUndo(undo)
}

// Caller holds the state lock. Keep pending entries across pipe failures.
func (r *privacyRecoveryState) writeUndo(undo privacyUndo) error {
	if err := json.NewEncoder(r.input).Encode(undo); err != nil {
		r.closePipe()
		return err
	}
	if r.records == nil {
		r.records = make(map[[2]string]privacyUndo)
	}
	r.records[undo.key()] = undo
	return nil
}

func clearPrivacyUndo(undo privacyUndo) {
	privacyRecovery.clear(undo)
}

func (r *privacyRecoveryState) clear(undo privacyUndo) {
	r.Lock()
	defer r.Unlock()
	if _, exists := r.records[undo.key()]; !exists {
		return
	}
	delete(r.records, undo.key())
	if r.input == nil {
		return
	}
	undo.Clear = true
	if err := json.NewEncoder(r.input).Encode(undo); err != nil || len(r.records) == 0 {
		r.closePipe()
	}
}

func (r *privacyRecoveryState) closePipe() {
	_ = r.input.Close()
	r.input = nil
}

func startPrivacyRecovery() (io.WriteCloser, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "-privacy-recovery-worker")
	cmd.Stderr = os.Stderr
	detachPrivacyRecovery(cmd)
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	ready := make(chan error, 1)
	go func() {
		var ack [1]byte
		_, err := io.ReadFull(output, ack[:])
		if err == nil && ack[0] != 1 {
			err = errors.New("invalid privacy recovery acknowledgement")
		}
		ready <- err
	}()
	select {
	case err = <-ready:
	case <-time.After(20 * time.Second):
		// Allow the previous worker to recover the display and audio baseline.
		err = errors.New("privacy recovery helper did not become ready")
		_ = cmd.Process.Kill()
	}
	_ = output.Close()
	go func() { _ = cmd.Wait() }()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	return input, nil
}

// RunPrivacyRecoveryWorker waits for host exit, including a lost parent pipe.
func RunPrivacyRecoveryWorker(in io.Reader, ready io.Writer) error {
	release, err := lockPrivacyRecovery()
	if err != nil {
		return err
	}
	defer release()
	if _, err := ready.Write([]byte{1}); err != nil {
		return err
	}
	recoverPrivacyPipe(in, applyPrivacyUndo, time.Sleep)
	return nil
}

func recoverPrivacyPipe(in io.Reader, restore func(privacyUndo) error, wait func(time.Duration)) {
	pending := make(map[[2]string]privacyUndo)
	d := json.NewDecoder(in)
	for {
		var undo privacyUndo
		if err := d.Decode(&undo); err != nil {
			if !errors.Is(err, io.EOF) {
				log.Printf("[privacy] recovery pipe ended: %v", err)
			}
			break
		}
		if undo.Clear {
			delete(pending, undo.key())
		} else {
			pending[undo.key()] = undo
		}
	}
	for _, delay := range []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second} {
		if len(pending) == 0 {
			return
		}
		wait(delay)
		for key, undo := range pending {
			if err := restore(undo); err != nil {
				log.Printf("[privacy] recovery for %s: %v", undo.Kind, err)
			} else {
				delete(pending, key)
			}
		}
	}
}

func applyPrivacyUndo(undo privacyUndo) error {
	switch undo.Kind {
	case "mac-audio":
		_, err := audioCommand("osascript", "-e", "set volume output muted false")
		return err
	case "pulse-audio":
		_, err := audioCommand("pactl", "set-sink-mute", undo.Target, "0")
		return err
	case "windows-audio":
		return restoreWindowsPrivacyAudio(undo.Target)
	case "mac-display", "mutter-display", "x11-display":
		return restorePrivacyDisplay(undo)
	default:
		return fmt.Errorf("unknown privacy recovery action %q", undo.Kind)
	}
}
