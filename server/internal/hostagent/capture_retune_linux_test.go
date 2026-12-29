//go:build linux

package hostagent

import (
	"testing"
)

func TestLinuxCLIWarmPolicy(t *testing.T) {
	for _, name := range []string{"x11grab+libx264", "x11grab+libx264_444", "x11grab+h264_nvenc_444", "x11grab+av1_vaapi"} {
		if linuxWarmPolicy(name, 120) == nil || linuxWarmPolicy(name, 1) != nil {
			t.Fatal(name)
		}
	}
	if linuxWarmPolicy("kmsgrab+h264_vaapi", 60) != nil || linuxWarmPolicy("x11grab+libx264", 60).admit == nil {
		t.Fatal("missing concurrency guard")
	}
}
