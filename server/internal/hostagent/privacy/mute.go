package privacy

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type RestoreMute func() error

func audioCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
func ApplyMute(state, on, off string, set func(bool) error) (RestoreMute, error) {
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
