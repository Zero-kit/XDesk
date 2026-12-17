//go:build !windows && !(darwin && cgo)

package hostagent

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func SampleCursor() CursorSample {
	return CursorSample{CursorShowing: true}
}

func InjectMouseRelative(dx, dy int) {}

func injectMouseOnDisplay(_ uint32, nx, ny float64) {}

func InjectMouseButton(button int, down bool) {}

func InjectMouseWheel(delta int) {}

func InjectKey(vk uint16, down bool) {}

func LockWorkstation() {}

func ResetInputState() {}

func muteOutput() (restoreMute, error) {
	sink, err := audioCommand("pactl", "get-default-sink")
	if err != nil || sink == "" {
		return nil, fmt.Errorf("pactl default sink unavailable: %v", err)
	}
	state, err := audioCommand("pactl", "get-sink-mute", sink)
	if err != nil {
		return nil, err
	}
	return muteCommand(state, "Mute: yes", "Mute: no", func(on bool) error {
		flag := "0"
		if on {
			flag = "1"
		}
		_, err := audioCommand("pactl", "set-sink-mute", sink, flag)
		return err
	})
}

func CurrentCursorShape() string { return "default" }

func displayGPU() string { return "" }

func xDisplay() DisplayInfo {
	if os.Getenv("DISPLAY") == "" {
		return DisplayInfo{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "xrandr", "--current").Output()
	if err != nil {
		return DisplayInfo{}
	}
	var active, current DisplayInfo
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if fields[1] == "connected" || fields[1] == "disconnected" {
			current = DisplayInfo{}
			if fields[1] == "connected" {
				current = DisplayInfo{ID: 1, Name: fields[0], IsMain: len(fields) > 2 && fields[2] == "primary"}
			}
			continue
		}
		if current.Name == "" || !strings.Contains(line, "*") {
			continue
		}
		if n, _ := fmt.Sscanf(fields[0], "%dx%d", &current.Width, &current.Height); n != 2 {
			continue
		}
		for _, f := range fields[1:] {
			if strings.Contains(f, "*") {
				hz, _ := strconv.ParseFloat(strings.TrimRight(f, "*+"), 64)
				current.RefreshRate = int(math.Round(hz))
			}
		}
		if current.IsMain {
			return current
		}
		if active.Name == "" {
			active = current
		}
	}
	return active
}

func PrimaryScreenInfo() (int, int)                { d := xDisplay(); return d.Width, d.Height }
func PrimaryRefreshRate() int                      { return xDisplay().RefreshRate }
func SetVirtualDisplay(_ bool, _, _, _ int) uint32 { return 0 }
func ListDisplays() []DisplayInfo {
	if d := xDisplay(); d.Width > 0 {
		return []DisplayInfo{d}
	}
	return []DisplayInfo{}
}

func clipboardCommand(ctx context.Context, write bool) *exec.Cmd {
	switch runtime.GOOS {
	case "darwin":
		if write {
			return exec.CommandContext(ctx, "pbcopy")
		}
		return exec.CommandContext(ctx, "pbpaste")
	case "linux":
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			if write {
				return exec.CommandContext(ctx, "wl-copy", "--type", "text/plain;charset=utf-8")
			}
			return exec.CommandContext(ctx, "wl-paste", "--no-newline", "--type", "text")
		}
		if os.Getenv("DISPLAY") != "" {
			mode := "-out"
			if write {
				mode = "-in"
			}
			return exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-target", "UTF8_STRING", mode)
		}
	}
	return nil
}

func WriteClipboardText(text string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if cmd := clipboardCommand(ctx, true); cmd != nil {
		cmd.Stdin = strings.NewReader(text)
		_ = cmd.Run()
	}
}

func ReadClipboardText() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if cmd := clipboardCommand(ctx, false); cmd != nil {
		if out, err := cmd.Output(); err == nil {
			return string(out)
		}
	}
	return ""
}
