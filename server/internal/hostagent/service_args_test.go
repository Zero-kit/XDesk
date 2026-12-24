package hostagent

import (
	"slices"
	"testing"
)

func TestPortForwardServiceArgsMigratesOnlyMatchingLegacyService(t *testing.T) {
	const settingsPath = `C:\Users\Desk User\AppData\Roaming\.xdesk\host_config.json`
	// A device name can resemble a flag. The original token and every other
	// option must carry over unchanged.
	original := []string{
		"-server", "https://example.test", "-token", "test-token", "-id=desktop",
		"-name", "-port-forward-settings", "-allow-terminal", "-virtual-res", "1920x1080",
	}
	want := append(slices.Clone(original), "-port-forward-settings", settingsPath)
	got := portForwardServiceArgs(original, "desktop", settingsPath)
	if !slices.Equal(got, want) {
		t.Fatalf("migration changed existing arguments: got %q, want %q", got, want)
	}
	for _, tc := range []struct {
		name     string
		args     []string
		deviceID string
	}{
		{"already migrated", got, "desktop"},
		{"inline settings", append(slices.Clone(original), "-port-forward-settings="+settingsPath), "desktop"},
		{"different device", original, "another-desktop"},
		{"unidentified service", []string{"-name", "desktop"}, "desktop"},
		{"incomplete arguments", []string{"-id=desktop", "-name"}, "desktop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := portForwardServiceArgs(tc.args, tc.deviceID, settingsPath); got != nil {
				t.Fatalf("unexpected migration: %q", got)
			}
		})
	}
}
