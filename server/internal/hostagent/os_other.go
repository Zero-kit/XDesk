//go:build !windows && !(darwin && cgo)

package hostagent

import (
	"os/exec"
	"runtime"
	"strings"
)

func SampleCursor() CursorSample {
	return CursorSample{CursorShowing: true}
}

func InjectMouseRelative(dx, dy int) {}

func InjectMouseAbsolute(nx, ny float64) {}

func InjectMouseButton(button int, down bool) {}

func InjectMouseWheel(delta int) {}

func InjectKey(vk uint16, down bool) {}

func LockWorkstation() {}

func ResetInputState() {}

func SetLocalAudioMuted(_ bool) {}

func CurrentCursorShape() string { return "default" }

func PrimaryScreenInfo() (int, int) {
	return 1920, 1080
}

func PrimaryRefreshRate() int {
	return 60
}

func SetVirtualDisplay(_ bool, _, _, _ int) uint32 {
	return 0
}

func ListDisplays() []DisplayInfo {
	return []DisplayInfo{{
		ID:          1,
		Name:        "主显示器",
		Width:       1920,
		Height:      1080,
		RefreshRate: 60,
		IsMain:      true,
	}}
}

func SetActiveDisplay(_ uint32) {}

func WriteClipboardText(text string) {
	if runtime.GOOS == "darwin" {
		cmd := exec.Command("pbcopy")
		cmd.Stdin = strings.NewReader(text)
		_ = cmd.Run()
	}
}

func ReadClipboardText() string {
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("pbpaste").Output()
		if err != nil {
			return ""
		}
		return string(out)
	}
	return ""
}
