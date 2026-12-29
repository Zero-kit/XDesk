//go:build !windows && !(darwin && cgo)

package privacy

import "fmt"

func MuteOutput() (RestoreMute, error) {
	sink, err := audioCommand("pactl", "get-default-sink")
	if err != nil || sink == "" {
		return nil, fmt.Errorf("pactl default sink unavailable: %v", err)
	}
	state, err := audioCommand("pactl", "get-sink-mute", sink)
	if err != nil {
		return nil, err
	}
	return ApplyMute(state, "Mute: yes", "Mute: no", recordedMute(privacyUndo{Kind: "pulse-audio", Target: sink}, func(on bool) error {
		flag := "0"
		if on {
			flag = "1"
		}
		_, err := audioCommand("pactl", "set-sink-mute", sink, flag)
		return err
	}))
}
