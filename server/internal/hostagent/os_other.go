//go:build !windows && !(darwin && cgo)

package hostagent

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"xdesk/server/internal/linuxclipboard"
)

var linuxTypeTextMu sync.Mutex

func linuxTypeTextTimeout(text string) time.Duration {
	return min(120*time.Second, max(2*time.Second, time.Duration(utf8.RuneCountInString(text))*25*time.Millisecond))
}

// InjectText types text via xdotool on Linux X11 sessions.
func InjectText(text string) {
	if runtime.GOOS != "linux" || os.Getenv("DISPLAY") == "" || text == "" {
		return
	}
	linuxTypeTextMu.Lock()
	defer linuxTypeTextMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), linuxTypeTextTimeout(text))
	defer cancel()
	_ = exec.CommandContext(ctx, "xdotool", "type", "--clearmodifiers", "--delay", "12", "--", text).Run()
}

func LockWorkstation() error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("desktop lock unavailable on %s", runtime.GOOS)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	session := os.Getenv("XDG_SESSION_ID")
	if session == "" {
		session = "auto"
	}
	command := func(name string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.WaitDelay = 250 * time.Millisecond
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	locked := func() bool {
		out, err := command("loginctl", "show-session", session, "--property=LockedHint", "--value")
		return err == nil && out == "yes"
	}
	if locked() {
		return nil
	}
	if _, err := command("loginctl", "lock-session", session); err != nil {
		if _, dbusErr := command("gdbus", "call", "--session", "--dest", "org.freedesktop.ScreenSaver", "--object-path", "/org/freedesktop/ScreenSaver", "--method", "org.freedesktop.ScreenSaver.Lock"); dbusErr != nil {
			return fmt.Errorf("desktop lock failed: loginctl: %v, screensaver: %w", err, dbusErr)
		}
	}
	return verifySessionLock(ctx, locked)
}

// X11 has no additional cursor tracking state to clear after targeted releases.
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
	return muteCommand(state, "Mute: yes", "Mute: no", recordedMute(privacyUndo{Kind: "pulse-audio", Target: sink}, func(on bool) error {
		flag := "0"
		if on {
			flag = "1"
		}
		_, err := audioCommand("pactl", "set-sink-mute", sink, flag)
		return err
	}))
}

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

func WriteClipboardText(text string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if cmd := clipboardCommand(ctx, true); cmd != nil {
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run() == nil
	}
	return false
}

// Command-line X11 and Wayland tools do not expose a shared change counter.
func clipboardRevision() uint64 { return 0 }

func ReadClipboardText() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if cmd := clipboardCommand(ctx, false); cmd != nil {
		return readClipboardCommand(ctx, cmd)
	}
	return ""
}

// Leave room for JSON escaping inside the 1 MiB QUIC control frame.
const maxClipboardTextBytes = 128 << 10

func readClipboardCommand(ctx context.Context, cmd *exec.Cmd) string {
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return ""
	}
	stop := context.AfterFunc(ctx, func() { _ = stdout.Close() })
	defer stop()
	text, err := io.ReadAll(io.LimitReader(stdout, maxClipboardTextBytes+1))
	if err != nil || len(text) > maxClipboardTextBytes {
		_ = stdout.Close()
		_ = cmd.Process.Kill()
	}
	if waitErr := cmd.Wait(); waitErr != nil || err != nil || len(text) > maxClipboardTextBytes || ctx.Err() != nil {
		return ""
	}
	return string(text)
}

func ReadClipboardImagePNG() ([]byte, bool) {
	return linuxclipboard.ReadPNG()
}

func WriteClipboardImagePNG(pngBytes []byte) bool {
	return linuxclipboard.WritePNG(pngBytes)
}

func displayEvents() func()                  { return func() {} }
func displayEpoch() uint64                   { return 0 }
func displaySnapshot() ([]DisplayInfo, bool) { return ListDisplays(), false }
