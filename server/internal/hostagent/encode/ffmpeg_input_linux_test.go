package encode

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

func TestLinuxCLIChromaAndRate(t *testing.T) {
	found := 0
	for _, c := range LinuxCandidates(120, 6000, false, false, true, false) {
		args := RateArgs(c.Args, 4000)
		switch c.Name {
		case "x11grab+libx264_444", "x11grab+h264_nvenc_444":
			found++
			if !slices.Contains(args, desktopIdleFilter(120, "yuv444p")) {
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
