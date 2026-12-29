//go:build darwin && cgo

package privacy

func MuteOutput() (RestoreMute, error) {
	state, err := audioCommand("osascript", "-e", "output muted of (get volume settings)")
	if err != nil {
		return nil, err
	}
	return ApplyMute(state, "true", "false", recordedMute(privacyUndo{Kind: "mac-audio"}, func(on bool) error {
		flag := "false"
		if on {
			flag = "true"
		}
		_, err := audioCommand("osascript", "-e", "set volume output muted "+flag)
		return err
	}))
}
