//go:build linux

package hostagent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLinuxDRMRenderNodeDiscovery(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "renderD128"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(dir, "renderD130")
	if err := os.Symlink("/dev/null", node); err != nil {
		t.Fatal(err)
	}
	if got := findDRMDevice(filepath.Join(dir, "renderD[0-9]*")); got != node {
		t.Fatalf("expected usable render node %s, got %q", node, got)
	}
}

func TestLinuxCLIWarmPolicy(t *testing.T) {
	for _, name := range []string{"x11grab+libx264", "x11grab+libx264_444", "x11grab+h264_nvenc_444", "x11grab+av1_vaapi"} {
		if linuxWarmPolicy(name, 120) == nil || linuxWarmPolicy(name, 1) != nil {
			t.Fatal(name)
		}
	}
	if linuxWarmPolicy("kmsgrab+h264_vaapi", 60) != nil || linuxWarmPolicy("x11grab+libx264", 60).admit == nil {
		t.Fatal("missing concurrency guard")
	}
	first := linuxCPUTime{total: 100, idle: 20}
	for _, tc := range []struct {
		last linuxCPUTime
		ok   bool
	}{
		{linuxCPUTime{total: 200, idle: 70}, true},
		{linuxCPUTime{total: 200, idle: 40, iowait: 70}, false},
		{first, false},
		{linuxCPUTime{total: 99, idle: 25}, false},
		{linuxCPUTime{total: 200, idle: 150}, false},
	} {
		if cpuCanOverlap(first, tc.last) != tc.ok {
			t.Fatal(tc)
		}
	}
}

func TestLinuxCLIChromaAndRate(t *testing.T) {
	found := 0
	for _, c := range buildLinuxCandidates(120, 6000, false, true, false) {
		args := ffmpegRateArgs(c.args, 4000)
		switch c.name {
		case "x11grab+libx264_444", "x11grab+h264_nvenc_444":
			found++
			if !slices.Contains(args, idleFilterFor(120, "yuv444p")) {
				t.Fatal(args)
			}
		}
		if slices.Contains(args, "libx264") {
			for option, want := range map[string]string{"-b:v": "4000k", "-maxrate": "4000k", "-bufsize": "2000k"} {
				if i := slices.Index(args, option); i < 0 || args[i+1] != want {
					t.Fatal(args)
				}
			}
		}
	}
	if found != 2 {
		t.Fatal("missing 4:4:4 source")
	}
}
