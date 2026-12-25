//go:build !windows && !(darwin && cgo)

package hostagent

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	linuxWarpTracker  centerWarpTracker
	linuxCursorLastMs int64
	linuxCursorLastX  int
	linuxCursorLastY  int
	linuxCursorHasPos bool
)

func SampleCursor() CursorSample {
	if runtime.GOOS != "linux" || os.Getenv("DISPLAY") == "" {
		return CursorSample{CursorShowing: true}
	}
	nowMs := time.Now().UnixMilli()
	// Throttle xdotool subprocess polling to ~120ms to avoid high CPU overhead.
	if nowMs-linuxCursorLastMs >= 120 {
		linuxCursorLastMs = nowMs
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		out, err := exec.CommandContext(ctx, "xdotool", "getmouselocation", "--shell").Output()
		cancel()
		if err == nil {
			var x, y int
			gotX, gotY := false, false
			for _, line := range strings.Split(string(out), "\n") {
				if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
					switch k {
					case "X":
						if n, e := strconv.Atoi(v); e == nil {
							x, gotX = n, true
						}
					case "Y":
						if n, e := strconv.Atoi(v); e == nil {
							y, gotY = n, true
						}
					}
				}
			}
			if gotX && gotY {
				linuxCursorLastX, linuxCursorLastY = x, y
				linuxCursorHasPos = true
			}
		}
	}
	if !linuxCursorHasPos {
		return CursorSample{CursorShowing: true}
	}
	warp := false
	if w, h := PrimaryScreenInfo(); w >= 100 && h >= 100 {
		warp = linuxWarpTracker.observe(linuxCursorLastX, linuxCursorLastY, w/2, h/2, nowMs)
	}
	return CursorSample{
		CursorShowing:      true,
		CenterWarpDetected: warp,
		X:                  linuxCursorLastX,
		Y:                  linuxCursorLastY,
	}
}

func xdotool(args ...string) {
	if runtime.GOOS != "linux" || os.Getenv("DISPLAY") == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_ = exec.CommandContext(ctx, "xdotool", args...).Run()
}

func InjectMouseRelative(dx, dy int) {
	if dx == 0 && dy == 0 {
		return
	}
	xdotool("mousemove_relative", "--", strconv.Itoa(dx), strconv.Itoa(dy))
}

func injectMouseOnDisplay(_ uint32, nx, ny float64) {
	d := xDisplay()
	if d.Width <= 0 || d.Height <= 0 {
		return
	}
	x := int(math.Round(min(1.0, max(0.0, nx)) * float64(d.Width-1)))
	y := int(math.Round(min(1.0, max(0.0, ny)) * float64(d.Height-1)))
	xdotool("mousemove", strconv.Itoa(x), strconv.Itoa(y))
}

func InjectMouseButton(button int, down bool) {
	xbtn := "1"
	switch button {
	case 0:
		xbtn = "1"
	case 1:
		xbtn = "2"
	case 2:
		xbtn = "3"
	default:
		return
	}
	action := "mouseup"
	if down {
		action = "mousedown"
	}
	xdotool(action, xbtn)
}

func InjectMouseWheelXY(dx, dy int) {
	if dy > 0 {
		xdotool("click", "4")
	} else if dy < 0 {
		xdotool("click", "5")
	}
	if dx < 0 {
		xdotool("click", "6")
	} else if dx > 0 {
		xdotool("click", "7")
	}
}

func vkToX11Keysym(vk uint16) string {
	switch vk {
	case 0x08:
		return "BackSpace"
	case 0x09:
		return "Tab"
	case 0x0D:
		return "Return"
	case 0x10:
		return "Shift_L"
	case 0x11:
		return "Control_L"
	case 0x12:
		return "Alt_L"
	case 0x14:
		return "Caps_Lock"
	case 0x1B:
		return "Escape"
	case 0x20:
		return "space"
	case 0x21:
		return "Prior"
	case 0x22:
		return "Next"
	case 0x23:
		return "End"
	case 0x24:
		return "Home"
	case 0x25:
		return "Left"
	case 0x26:
		return "Up"
	case 0x27:
		return "Right"
	case 0x28:
		return "Down"
	case 0x2E:
		return "Delete"
	case 0x5B:
		return "Super_L"
	case 0x5C:
		return "Super_R"
	case 0x6A:
		return "KP_Multiply"
	case 0x6B:
		return "KP_Add"
	case 0x6D:
		return "KP_Subtract"
	case 0x6E:
		return "KP_Decimal"
	case 0x6F:
		return "KP_Divide"
	case 0x90:
		return "Num_Lock"
	}
	if vk >= 0x60 && vk <= 0x69 {
		return fmt.Sprintf("KP_%d", vk-0x60)
	}
	if vk >= 0x70 && vk <= 0x7B {
		return fmt.Sprintf("F%d", vk-0x6F)
	}
	if vk >= 0x30 && vk <= 0x39 {
		return string(rune(vk))
	}
	if vk >= 0x41 && vk <= 0x5A {
		return string(rune(vk + 32))
	}
	return ""
}

func InjectKey(vk uint16, down bool) {
	ks := vkToX11Keysym(vk)
	if ks == "" {
		return
	}
	action := "keyup"
	if down {
		action = "keydown"
	}
	xdotool(action, ks)
}

var linuxTypeTextMu sync.Mutex

// InjectText types text via xdotool on Linux X11 sessions.
func InjectText(text string) {
	if runtime.GOOS != "linux" || os.Getenv("DISPLAY") == "" || text == "" {
		return
	}
	linuxTypeTextMu.Lock()
	defer linuxTypeTextMu.Unlock()
	timeout := min(30*time.Second, max(2*time.Second, time.Duration(len(text))*25*time.Millisecond))
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_ = exec.CommandContext(ctx, "xdotool", "type", "--clearmodifiers", "--delay", "12", "--", text).Run()
}

func LockWorkstation() {}

func ResetInputState() {
	for _, ks := range []string{"Shift_L", "Control_L", "Alt_L", "Super_L", "Super_R"} {
		xdotool("keyup", ks)
	}
	for _, b := range []string{"1", "2", "3"} {
		xdotool("mouseup", b)
	}
}

func CaptureCursorImage() (CursorImage, bool) {
	return CursorImage{}, false
}

func muteOutput() (restoreMute, error) {
	sink, err := audioCommand("pactl", "get-default-sink")
	if err != nil || sink == "" {
		return nil, fmt.Errorf("pactl default sink unavailable: %v", err)
	}
	state, err := audioCommand("pactl", "get-sink-mute", sink)
	if err != nil {
		return nil, err
	}
	return muteCommand(state, "Mute: yes", "Mute: no", recordedMute(privacyUndo{Kind: "pulse-audio", Target: sink}, func(on bool) error {
		flag := "0"
		if on {
			flag = "1"
		}
		_, err := audioCommand("pactl", "set-sink-mute", sink, flag)
		return err
	}))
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
				for _, prefix := range []string{"VIRTUAL", "HEADLESS", "VKMS", "DUMMY"} {
					if strings.HasPrefix(strings.ToUpper(fields[0]), prefix) {
						current.IsVirtual = true
						break
					}
				}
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

func clipboardImageCommand(ctx context.Context, write bool) *exec.Cmd {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if write {
			if p, err := exec.LookPath("wl-copy"); err == nil {
				return exec.CommandContext(ctx, p, "--type", "image/png")
			}
		} else {
			if p, err := exec.LookPath("wl-paste"); err == nil {
				return exec.CommandContext(ctx, p, "--no-newline", "--type", "image/png")
			}
		}
	}
	if p, err := exec.LookPath("xclip"); err == nil {
		if write {
			return exec.CommandContext(ctx, p, "-selection", "clipboard", "-t", "image/png", "-i")
		}
		return exec.CommandContext(ctx, p, "-selection", "clipboard", "-t", "image/png", "-o")
	}
	return nil
}

func ReadClipboardImagePNG() ([]byte, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := clipboardImageCommand(ctx, false)
	if cmd == nil {
		return nil, false
	}
	out, err := cmd.Output()
	if err != nil || len(out) == 0 || len(out) > clipboardImageMaxBytes {
		return nil, false
	}
	if len(out) < 8 || string(out[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, false
	}
	return out, true
}

func WriteClipboardImagePNG(pngBytes []byte) bool {
	if len(pngBytes) == 0 || len(pngBytes) > clipboardImageMaxBytes {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := clipboardImageCommand(ctx, true)
	if cmd == nil {
		return false
	}
	cmd.Stdin = bytes.NewReader(pngBytes)
	return cmd.Run() == nil
}

func displayEvents() func()                  { return func() {} }
func displayEpoch() uint64                   { return 0 }
func displaySnapshot() ([]DisplayInfo, bool) { return ListDisplays(), false }
