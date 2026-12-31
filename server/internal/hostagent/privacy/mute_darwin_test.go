//go:build darwin && cgo

package privacy

import (
	"strconv"
	"testing"
)

func TestReadDefaultOutput(t *testing.T) {
	uid, err := defaultOutputUID()
	if err != nil {
		t.Skip(err)
	}
	muted, err := deviceMute(uid, false, false)
	if err != nil {
		t.Skip(err)
	}
	t.Log("resolved default output by UID and read the mute property")
	if testing.Short() {
		return
	}
	state, err := audioCommand("osascript", "-e", "output muted of (get volume settings)")
	if err != nil {
		t.Skip(err)
	}
	if state != strconv.FormatBool(muted) {
		t.Fatal("CoreAudio and legacy mute reads disagree")
	}
}
