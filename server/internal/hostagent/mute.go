package hostagent

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"time"
)

type restoreMute func() error

// Only undo a mute we actually applied. A nil restore is an already muted device.
type localMute struct {
	active  bool
	restore restoreMute
}

func (m *localMute) begin(apply func() (restoreMute, error)) {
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
func (m *localMute) end() {
	if m.restore != nil {
		if err := m.restore(); err != nil {
			log.Printf("[audio] restore local output: %v", err)
			return
		}
	}
	*m = localMute{}
}
func (a *Agent) muteFor(slot *peerSlot) {
	if !a.cfg.PrivacyScreen {
		return
	}
	a.peersMu.Lock()
	defer a.peersMu.Unlock()
	if a.peers[slot.id] == slot && slot.ctx.Err() == nil {
		a.mute.begin(muteOutput)
		SetPrivacyBlackout(true)
	}
}
func (a *Agent) restoreOutput() {
	a.peersMu.Lock()
	defer a.peersMu.Unlock()
	a.mute.end()
	SetPrivacyBlackout(false)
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
