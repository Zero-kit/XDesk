package hostagent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

type restoreMute func() error

var privacyOwner atomic.Pointer[Agent]

func emergencyPrivacyOff() {
	if a := privacyOwner.Load(); a != nil {
		a.restoreOutput()
		return
	}
	SetPrivacyBlackout(false)
}

// Only undo a mute we actually applied. A nil restore is an already muted device.
type localMute struct {
	active  bool
	restore restoreMute
	retry   *time.Timer
}

func (m *localMute) begin(apply func() (restoreMute, error)) {
	m.cancelRetry()
	if m.active {
		return
	}
	undo, err := apply()
	if err != nil {
		log.Printf("[audio] local mute unavailable: %v", err)
		return
	}
	m.active, m.restore = true, undo
}
func (m *localMute) end() bool {
	if m.restore != nil {
		if err := m.restore(); err != nil {
			log.Printf("[audio] restore local output: %v", err)
			return false
		}
	}
	m.cancelRetry()
	*m = localMute{}
	return true
}

func (m *localMute) cancelRetry() {
	if m.retry != nil {
		m.retry.Stop()
		m.retry = nil
	}
}

type privacyState struct {
	Type     string `json:"type"`
	ID       string `json:"id,omitempty"`
	Enabled  bool   `json:"enabled"`
	Complete bool   `json:"complete"`
}

// A partial change still needs a visible off switch. Never infer success
// from the requested setting, including when a restore is being retried.
func (a *Agent) privacyStateLocked() privacyState {
	display, covered := privacyDisplayState()
	enabled := display || a.mute.active
	complete := !enabled
	if a.privacyActive.Load() {
		complete = covered && a.mute.active
	}
	return privacyState{Type: "privacy.state", Enabled: enabled, Complete: complete}
}

// Platform retries finish outside the original request. Release privacyMu
// first to preserve the outputMu -> privacyMu lock order.
func reportPrivacyChange() {
	if a := privacyOwner.Load(); a != nil {
		a.outputMu.Lock()
		a.publishPrivacyLocked(nil, "")
		a.outputMu.Unlock()
	}
}

func (a *Agent) sendCurrentPrivacy(ps *peerSession) {
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	payload, _ := json.Marshal(a.privacyStateLocked())
	a.sendCtrlJSON(ps, payload)
}

// Called under outputMu so a later restore cannot overtake a toggle.
// Only the requester receives its correlation ID.
func (a *Agent) publishPrivacyLocked(requester *peerSession, id string) {
	state := a.privacyStateLocked()
	snapshot, _ := json.Marshal(state)
	for _, ps := range a.displayPeers() {
		if ps == requester {
			state.ID = id
			payload, _ := json.Marshal(state)
			a.sendCtrlJSON(ps, payload)
		} else {
			a.sendCtrlJSON(ps, snapshot)
		}
	}
}

func (a *Agent) muteFor(slot *peerSlot) {
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	a.peersMu.Lock()
	active := a.peers[slot.id] == slot && slot.ctx.Err() == nil
	ps := slot.peer
	a.peersMu.Unlock()
	if active && ps != nil {
		// A validated candidate inherits the live desktop's output state.
		// Reapplying defaults here would undo a manual restore on each probe.
		if a.cfg.PrivacyScreen && ps.handoverFrom == nil {
			a.enablePrivacyLocked()
			a.publishPrivacyLocked(nil, "")
		} else if slot.kind != "rtc.offer" {
			// WebRTC gets its initial state when ctrl-reliable opens.
			payload, _ := json.Marshal(a.privacyStateLocked())
			a.sendCtrlJSON(ps, payload)
		}
	}
}

func (a *Agent) enablePrivacyLocked() {
	a.previewMu.Lock()
	a.setPrivacyActive(true)
	if a.previewCancel != nil {
		a.previewCancel()
	}
	a.previewMu.Unlock()
	SetPrivacyBlackout(true)
	a.mute.begin(muteOutput)
}

func (a *Agent) setPeerPrivacy(ps *peerSession, on bool, id string) {
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	a.peersMu.Lock()
	active := false
	for _, slot := range a.peers {
		if slot.peer == ps && slot.ctx.Err() == nil && ps.rootCtx.Err() == nil {
			active = true
			break
		}
	}
	a.peersMu.Unlock()
	if !active {
		return
	}
	if on {
		a.enablePrivacyLocked()
	} else {
		a.restoreOutputLocked()
	}
	a.publishPrivacyLocked(ps, id)
}

func (a *Agent) restoreOutput() {
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	a.restoreOutputLocked()
	a.publishPrivacyLocked(nil, "")
}

func (a *Agent) restoreOutputLocked() {
	SetPrivacyBlackout(false)
	a.setPrivacyActive(false)
	if !a.mute.end() && a.mute.retry == nil {
		a.scheduleMuteRestoreLocked(time.Second)
	}
}

func (a *Agent) scheduleMuteRestoreLocked(delay time.Duration) {
	var retry *time.Timer
	retry = time.AfterFunc(delay, func() {
		a.outputMu.Lock()
		defer a.outputMu.Unlock()
		if a.mute.retry != retry {
			return
		}
		a.mute.retry = nil
		if a.mute.end() {
			a.publishPrivacyLocked(nil, "")
		} else if delay < 4*time.Second {
			a.scheduleMuteRestoreLocked(delay * 2)
		}
	})
	a.mute.retry = retry
}

func audioCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
func muteCommand(state, on, off string, set func(bool) error) (restoreMute, error) {
	if state == on {
		return nil, nil
	}
	if state != off {
		return nil, fmt.Errorf("unknown mute state %q", state)
	}
	if err := set(true); err != nil {
		return nil, err
	}
	return func() error { return set(false) }, nil
}

func recordedMute(undo privacyUndo, set func(bool) error) func(bool) error {
	return func(on bool) error {
		if on {
			if err := recordPrivacyUndo(undo); err != nil {
				return err
			}
		}
		if err := set(on); err != nil {
			return err
		}
		if !on {
			clearPrivacyUndo(undo)
		}
		return nil
	}
}
