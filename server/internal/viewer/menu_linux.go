//go:build linux && !android && cgo

package viewer

/*
#include "ui_linux.h"
*/
import "C"

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	"xdesk/server/internal/viewer/clipboard"
	"xdesk/server/internal/viewer/desktop"
)

var linuxMenuTheme, linuxMaxHz atomic.Int32
var linuxStreamState atomic.Pointer[linuxStreamInfo]

type linuxStreamInfo struct {
	quality      string
	fps, bitrate int
	pipeline     string
}

func linuxDarkMenu() int {
	theme := desktop.Theme(linuxMenuTheme.Load())
	if theme == desktop.ThemeDark || (theme == desktop.ThemeSystem && strings.Contains(strings.ToLower(os.Getenv("GTK_THEME")), "dark")) {
		return 1
	}
	return 0
}

func linuxControlsHint(s *Session) string {
	hint := Localized("Ctrl+Alt+O 会话 · Ctrl+Alt+A 声音 · Ctrl+Shift+I 性能", "Ctrl+Alt+O Session · Ctrl+Alt+A Audio · Ctrl+Shift+I Stats")
	if s.fixedScreenShare() {
		return hint
	}
	hint += Localized(" · Ctrl+Alt+V 仅观看 / 控制", " · Ctrl+Alt+V View / control")
	if len(nativeSelection.Confirmed()) > 1 {
		hint += Localized(" · Ctrl+Alt+D 切屏", " · Ctrl+Alt+D Display")
	}
	if s.ViewOnly() {
		return hint
	}
	hint += Localized(" · Ctrl+Alt+L 锁鼠 · Ctrl+Alt+Shift+L 自动", " · Ctrl+Alt+L Lock · Ctrl+Alt+Shift+L Auto")
	if s.RemoteOS() == "windows" {
		hint += Localized(" · Ctrl+Alt+Shift+M 管理显示器", " · Ctrl+Alt+Shift+M Manage displays")
	}
	return hint
}

func linuxSessionInfo(s *Session) string {
	lines := []string{}
	if state := linuxStreamState.Load(); state != nil {
		if state.quality != "" {
			lines = append(lines, state.quality)
		}
		if state.fps > 0 {
			lines = append(lines, fmt.Sprintf("%d FPS", state.fps))
		}
		if state.bitrate > 0 {
			lines = append(lines, fmt.Sprintf("%d kbps", state.bitrate))
		}
		if state.pipeline != "" {
			lines = append(lines, state.pipeline)
		}
	}
	if hz := linuxMaxHz.Load(); hz > 0 {
		lines = append(lines, fmt.Sprintf("%d Hz", hz))
	}
	info := strings.Join(lines, " · ")
	if s.fixedScreenShare() {
		return info + "\n" + Localized("屏幕共享 · 仅观看", "Screen share · View only")
	}
	return info + "\n" + linuxControlsHint(s) + "\n" + Localized("Ctrl+Alt+1/2/3 画质 · 7/8/9/0 帧率 · C 色度", "Ctrl+Alt+1/2/3 Quality · 7/8/9/0 FPS · C Chroma")
}

// Keep modal interaction on the SDL thread. Only menu actions run through
// this callback. No stream or input lock is held while waiting for the user.
type linuxPicker func(*Session, string, string, []string) int

func linuxSessionMenu(s *Session, pick linuxPicker) (screenshot bool) {
	canControl := func() bool { return !s.fixedScreenShare() && !s.ViewOnly() }
	title := Localized("会话", "Session")
	choices := []string{Localized("刷新画面", "Refresh"), Localized("重新连接", "Reconnect")}
	if canControl() {
		choices = append(choices, Localized("输入设置", "Input"), Localized("隐私与电源", "Privacy & power"))
		if len(s.NativeShortcuts()) > 0 {
			choices = append(choices, Localized("常用快捷键", "Common shortcuts"))
		}
	}
	// A local capture is also available for view-only and mobile shares.
	choice := pick(s, title, linuxSessionInfo(s), append(choices, Localized("本地截图", "Screenshot")))
	if choice == len(choices) {
		return true
	}
	switch choice {
	case 0:
		s.RefreshStream()
	case 1:
		go s.Reconnect()
	case 2:
		if !canControl() {
			return
		}
		remote := s.routed().remoteCursor.Load()
		cursorLabel := Localized("使用远程光标", "Use remote cursor")
		if remote {
			cursorLabel = Localized("使用本地光标", "Use local cursor")
		}
		names := s.nativeClipboardLabels()
		clip := Localized("剪贴板", "Clipboard")
		info := clip
		options := []string{cursorLabel}
		var modeLabel string
		if len(names) > 0 {
			mode := min(s.routed().clipboard.Mode(), uint32(len(names)-1))
			modeLabel = names[mode]
			info += " · " + modeLabel
			options = append(options, clip)
		}
		swap := s.routed().cmdCtrlSwap.Load()
		swapLabel := Localized("互换 Cmd / Ctrl", "Swap Cmd / Ctrl")
		if swap {
			swapLabel = Localized("恢复 Cmd / Ctrl", "Restore Cmd / Ctrl")
		}
		options = append(options, swapLabel)
		choice := pick(s, choices[2], info, options)
		if !canControl() {
			return
		}
		switch choice {
		case 0:
			s.SetRemoteCursor(!remote)
		case len(options) - 1:
			s.SetCmdCtrlSwap(!swap)
		case 1:
			s.changeNativeClipboardMode(pick(s, clip, Localized("本次会话", "This session")+" · "+modeLabel, names))
		}
	case 3:
		if !canControl() {
			return
		}
		blank := !s.routed().privacyMode.Load()
		privacy := Localized("开启黑屏", "Blank screen")
		if !blank {
			privacy = Localized("恢复画面", "Restore display")
		}
		labels := []string{privacy, Localized("锁屏", "Lock"), Localized("睡眠", "Sleep"), Localized("重启", "Restart"), Localized("关机", "Shut down")}
		action := pick(s, choices[3], s.cfg.DeviceName, labels)
		if !canControl() || action < 0 || action >= len(labels) {
			return
		}
		if action == 0 {
			s.SetPrivacyBlackout(blank)
			return
		}
		if pick(s, labels[action], Localized("确认在远端执行此操作？", "Perform this action on the host?")+"\n"+s.cfg.DeviceName, []string{labels[action]}) == 0 && canControl() {
			s.SendPowerAction([]string{"", "lock", "sleep", "restart", "shutdown"}[action])
		}
	case 4:
		shortcuts := s.NativeShortcuts()
		if len(shortcuts) == 0 || len(choices) <= 4 {
			return
		}
		labels := make([]string, len(shortcuts))
		details := []string{s.cfg.DeviceName}
		for i, item := range shortcuts {
			labels[i] = item.Combo
			details = append(details, item.Title+" · "+item.Combo)
		}
		if i := pick(s, choices[4], strings.Join(details, "\n"), labels); i >= 0 && i < len(shortcuts) {
			s.SendNativeShortcut(shortcuts[i].Combo)
		}
	}
	return false
}

//export xdeskLinuxSessionMenu
func xdeskLinuxSessionMenu() C.int {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s == nil {
		return -1
	}
	s.ResetInput()
	screenshot := linuxSessionMenu(s, pickLinuxDisplayMenu)
	active := s.routed()
	flags := C.int(0)
	if active.clipboard.Mode() != clipboard.Off {
		flags |= C.XD_MENU_CLIPBOARD
	}
	if active.remoteCursor.Load() {
		flags |= C.XD_MENU_REMOTE_CURSOR
	}
	if screenshot {
		flags |= C.XD_MENU_SCREENSHOT
	}
	return flags
}
