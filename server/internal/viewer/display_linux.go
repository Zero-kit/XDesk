//go:build linux && !android && cgo

package viewer

/*
#include <stdlib.h>
#include "ui_linux.h"
*/
import "C"

import (
	"fmt"
	"slices"
	"time"
	"unsafe"
)

func pickLinuxDisplayMenu(s *Session, title, message string, labels []string) int {
	if len(labels) == 0 {
		return -1
	}
	cTitle, cMessage := C.CString(title), C.CString(message)
	cancel := C.CString(Localized("取消", "Cancel"))
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cMessage))
	defer C.free(unsafe.Pointer(cancel))
	buttons := make([]*C.char, len(labels))
	for i, label := range labels {
		buttons[i] = C.CString(label)
		defer C.free(unsafe.Pointer(buttons[i]))
	}
	choice := int(C.xdesk_linux_pick_display_menu(cTitle, cMessage, &buttons[0], C.int(len(buttons)), cancel, C.int(linuxDarkMenu())))
	if choice == -2 {
		s.notifyTransientStatus(Localized("无法打开菜单", "Could not open the menu"), 4*time.Second)
	}
	return choice
}

func pickLinuxDisplayEntry(s *Session, title string, labels []string) int {
	const pageSize = 4
	for page := 0; len(labels) > 0; {
		start := page * pageSize
		end := min(start+pageSize, len(labels))
		buttons := slices.Clone(labels[start:end])
		if page > 0 {
			buttons = append(buttons, Localized("上一页", "Previous"))
		}
		if end < len(labels) {
			buttons = append(buttons, Localized("下一页", "Next"))
		}
		choice := pickLinuxDisplayMenu(s, title, fmt.Sprintf("%d / %d", page+1, (len(labels)+pageSize-1)/pageSize), buttons)
		switch {
		case choice < 0 || choice >= len(buttons):
			return -1
		case choice < end-start:
			return start + choice
		case page > 0 && choice == end-start:
			page--
		default:
			page++
		}
	}
	return -1
}

func linuxModeLabel(mode DisplayMode) string {
	return fmt.Sprintf("%d×%d @ %d Hz", mode.Width, mode.Height, mode.RefreshRate)
}

func linuxDisplayInventory() []DisplayTab {
	nativeSelection.mu.Lock()
	defer nativeSelection.mu.Unlock()
	return nativeSelection.confirmed
}

func refreshLinuxDisplayMenu() {
	nativeSelection.mu.Lock()
	defer nativeSelection.mu.Unlock()
	renderNativeDisplays(nativeSelection.visible())
}

func createLinuxDisplay(s *Session, tabs []DisplayTab) {
	presets, supported := extensionModeChoices(tabs)
	labels := []string{Localized("使用被控端默认设置", "Use host defaults")}
	for _, mode := range presets {
		labels = append(labels, linuxModeLabel(mode))
	}
	if len(supported) > 0 {
		labels = append(labels, Localized("更多分辨率…", "More resolutions…"))
	}
	title := Localized("添加无线副屏", "Add wireless display")
	var mode DisplayMode
	switch choice := pickLinuxDisplayEntry(s, title, labels); {
	case choice < 0:
		return
	case choice == 0:
	case choice <= len(presets):
		mode = presets[choice-1]
	default:
		labels = labels[:0]
		for _, option := range supported {
			labels = append(labels, linuxModeLabel(option))
		}
		i := pickLinuxDisplayEntry(s, title, labels)
		if i < 0 {
			return
		}
		mode = supported[i]
	}
	if canAddManagedDisplay(linuxDisplayInventory()) {
		s.requestDisplayOperation("display.extend", 0, mode, refreshLinuxDisplayMenu)
	}
}

//export xdeskLinuxDisplaysReady
func xdeskLinuxDisplaysReady() { refreshLinuxDisplayMenu() }

//export xdeskLinuxManageDisplay
func xdeskLinuxManageDisplay(id C.uint32_t) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s == nil || s.ViewOnly() || s.RemoteOS() != "windows" {
		return
	}
	manageLinuxDisplay(s, uint32(id))
}

func manageLinuxDisplay(s *Session, target uint32) {
	s.ResetInput()
	notice := func(msg string) { s.routed().notifyTransientStatus(msg, 4*time.Second) }
	tabs := linuxDisplayInventory()
	if len(tabs) == 0 {
		notice(Localized("正在等待显示器列表，请稍后再试", "Waiting for the display list. Try again shortly."))
		return
	}
	if busy := s.displayBusy(); busy != "" {
		pickLinuxDisplayMenu(s, Localized("显示器", "Displays"), busy, []string{Localized("确定", "OK")})
		return
	}
	if target == 0 {
		title := Localized("管理显示器", "Manage displays")
		var labels []string
		canAdd := canAddManagedDisplay(tabs)
		if canAdd {
			labels = append(labels, Localized("添加无线副屏", "Add wireless display"))
		}
		var managed []DisplayTab
		for _, tab := range tabs {
			if tab.Managed {
				managed = append(managed, tab)
				labels = append(labels, tab.Name)
			}
		}
		if len(labels) == 0 {
			notice(Localized("当前没有可管理的虚拟显示器", "No virtual displays are available to manage."))
			return
		}
		i := pickLinuxDisplayEntry(s, title, labels)
		if i < 0 || i >= len(labels) {
			return
		}
		if canAdd {
			if i == 0 {
				createLinuxDisplay(s, tabs)
				return
			}
			i--
		}
		target = managed[i].ID
	}
	index := slices.IndexFunc(tabs, func(tab DisplayTab) bool { return tab.ID == target && tab.Managed })
	if index < 0 {
		notice(Localized("此显示器已无法管理", "This display can no longer be managed."))
		return
	}
	tab := tabs[index]
	var labels []string
	if len(tab.Modes) != 0 {
		labels = append(labels, Localized("调整分辨率与刷新率", "Change resolution and refresh rate"))
	}
	if canRemoveManagedDisplay(tabs, tab.ID) {
		labels = append(labels, Localized("移除副屏", "Remove display"))
	}
	if len(labels) == 0 {
		notice(Localized("此虚拟显示器没有可用的管理操作", "No management actions are available for this virtual display."))
		return
	}
	choice := pickLinuxDisplayMenu(s, tab.Name, tab.tooltip(), labels)
	if choice < 0 {
		return
	}
	if choice == 0 && len(tab.Modes) != 0 {
		labels = labels[:0]
		for _, mode := range tab.Modes {
			label := linuxModeLabel(mode)
			if mode == (DisplayMode{Width: tab.Width, Height: tab.Height, RefreshRate: tab.RefreshRate}) {
				label = "✓ " + label
			}
			labels = append(labels, label)
		}
		if i := pickLinuxDisplayEntry(s, tab.Name, labels); i >= 0 {
			s.requestDisplayOperation("display.mode", tab.ID, tab.Modes[i], refreshLinuxDisplayMenu)
		}
		return
	}
	message := Localized("此屏幕上的窗口将移到主屏或另一块可用屏幕。", "Windows on this display will move to the primary or another available display.")
	title := fmt.Sprintf(Localized("移除 %s？", "Remove %s?"), tab.Name)
	if pickLinuxDisplayMenu(s, title, message, []string{Localized("移除副屏", "Remove display")}) == 0 &&
		canRemoveManagedDisplay(linuxDisplayInventory(), tab.ID) {
		s.requestDisplayOperation("display.remove", tab.ID, DisplayMode{}, refreshLinuxDisplayMenu)
	}
}
