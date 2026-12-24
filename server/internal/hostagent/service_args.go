package hostagent

import (
	"slices"
	"strings"
)

// portForwardServiceArgs returns the updated worker arguments, or nil when
// this registration already has forwarding settings or belongs to another device.
func portForwardServiceArgs(args []string, deviceID, settingsPath string) []string {
	if deviceID == "" || settingsPath == "" {
		return nil
	}
	var registeredID string
	for i := 0; i < len(args); i++ {
		key, value, inline := strings.Cut(args[i], "=")
		if key == "--" {
			return nil
		}
		if strings.HasPrefix(key, "--") {
			key = key[1:]
		}
		switch key {
		case "-port-forward-settings":
			return nil
		case "-server", "-token", "-username", "-password", "-id", "-name", "-fps", "-bitrate", "-launchers",
			"-virtual-res", "-virtual-hz", "-ppid", "-port-forward-controller":
			if !inline {
				if i+1 == len(args) {
					return nil
				}
				i++
				value = args[i]
			}
			if key == "-id" {
				registeredID = value
			}
		}
	}
	if registeredID != deviceID {
		return nil
	}
	return append(slices.Clone(args), "-port-forward-settings", settingsPath)
}
