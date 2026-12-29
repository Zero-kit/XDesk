//go:build windows

package viewer

import (
	"fmt"
	"slices"
)

func (s *Session) pickWindowsExtension(hwnd uintptr, anchor winRect, tabs []DisplayTab) {
	presets, supported := extensionModeChoices(tabs)
	const defaults, more = 1, 2
	menu := []winMenuItem{{Label: Localized("使用被控端默认设置", "Use host defaults"), Cmd: defaults}}
	for i, m := range presets {
		menu = append(menu, winMenuItem{Label: fmt.Sprintf("%d×%d @ %d Hz", m.Width, m.Height, m.RefreshRate), Cmd: uintptr(i + 3)})
	}
	if len(supported) > 0 {
		menu = append(menu, winMenuItem{Separator: true}, winMenuItem{Label: Localized("更多分辨率…", "More resolutions…"), Cmd: more})
	}
	choice := int(pickWinMenu(hwnd, anchor, menu))
	switch {
	case choice == defaults:
		s.requestWindowsExtension(DisplayMode{})
	case choice == more && len(supported) > 0:
		if mode, ok := pickDisplayMode(hwnd, anchor, supported, nil); ok {
			s.requestWindowsExtension(mode)
		}
	case choice >= 3 && choice-3 < len(presets):
		s.requestWindowsExtension(presets[choice-3])
	}
}

func pickDisplayMode(hwnd uintptr, anchor winRect, modes []DisplayMode, current *DisplayTab) (DisplayMode, bool) {
	if len(modes) == 0 {
		return DisplayMode{}, false
	}
	type resolution struct{ width, height int }
	var resolutions []resolution
	rates := map[resolution][]DisplayMode{}
	for _, mode := range modes {
		size := resolution{mode.Width, mode.Height}
		if len(rates[size]) == 0 {
			resolutions = append(resolutions, size)
		}
		rates[size] = append(rates[size], mode)
	}
	menu := make([]winMenuItem, 0, len(resolutions)+1)
	menu = append(menu, winMenuItem{Header: true, Label: Localized("分辨率", "Resolution")})
	for i, size := range resolutions {
		menu = append(menu, winMenuItem{Label: fmt.Sprintf("%d×%d", size.width, size.height), Cmd: uintptr(i + 1), Checked: current != nil && current.Width == size.width && current.Height == size.height})
	}
	choice := int(pickDisplayModePage(hwnd, anchor, menu))
	if choice <= 0 || choice > len(resolutions) {
		return DisplayMode{}, false
	}
	options := rates[resolutions[choice-1]]
	if len(options) == 1 {
		return options[0], true
	}
	menu = []winMenuItem{{Header: true, Label: Localized("刷新率", "Refresh rate")}}
	for i, mode := range options {
		menu = append(menu, winMenuItem{Label: fmt.Sprintf("%d Hz", mode.RefreshRate), Cmd: uintptr(i + 1), Checked: current != nil && current.Width == mode.Width && current.Height == mode.Height && current.RefreshRate == mode.RefreshRate})
	}
	choice = int(pickDisplayModePage(hwnd, anchor, menu))
	if choice <= 0 || choice > len(options) {
		return DisplayMode{}, false
	}
	return options[choice-1], true
}

func pickDisplayModePage(hwnd uintptr, anchor winRect, items []winMenuItem) uintptr {
	if len(items) < 2 {
		return 0
	}
	const pageSize = 8
	header, options := items[0], items[1:]
	page := 0
	for {
		start, end := page*pageSize, min((page+1)*pageSize, len(options))
		menu := []winMenuItem{header}
		menu = append(menu, options[start:end]...)
		const previous, next = ^uintptr(0) - 1, ^uintptr(0) - 2
		if page > 0 {
			menu = append(menu, winMenuItem{Label: Localized("上一页", "Previous page"), Cmd: previous})
		}
		if end < len(options) {
			menu = append(menu, winMenuItem{Label: Localized("下一页", "Next page"), Cmd: next})
		}
		switch choice := pickWinMenu(hwnd, anchor, menu); choice {
		case previous:
			page--
		case next:
			page++
		default:
			return choice
		}
	}
}

func (s *Session) requestWindowsExtension(m DisplayMode) {
	s.requestDisplayOperation("display.extend", 0, m, refreshWinDisplayUI)
}

func refreshWinDisplayUI() {
	winUI.mu.Lock()
	hwnd := winUI.hwnd
	winUI.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAppUpdateUI, 0, 0)
	}
}

func winDisplayRemovable(id uint32) bool {
	winUI.mu.Lock()
	defer winUI.mu.Unlock()
	return canRemoveManagedDisplay(winUI.displayTabs, id)
}

func confirmWinDisplayRemoval(hwnd uintptr, s *Session, tab DisplayTab) {
	if s == nil || s.ViewOnly() || s.displayBusy() != "" || !winDisplayRemovable(tab.ID) {
		return
	}
	title := fmt.Sprintf(Localized("移除 %s？", "Remove %s?"), tab.Name)
	description := Localized("此屏幕上的窗口将移到主屏或另一块可用屏幕。", "Windows on this display will move to the primary or another available display.")
	if showShadcnWinConfirm(hwnd, title, description, Localized("移除副屏", "Remove display")) &&
		!s.ViewOnly() && winDisplayRemovable(tab.ID) {
		s.requestDisplayOperation("display.remove", tab.ID, DisplayMode{}, refreshWinDisplayUI)
	}
}

func changeWinDisplayMode(hwnd uintptr, s *Session, anchor winRect, tab DisplayTab) {
	if mode, ok := pickDisplayMode(hwnd, anchor, tab.Modes, &tab); ok {
		s.requestDisplayOperation("display.mode", tab.ID, mode, refreshWinDisplayUI)
	}
}

func showWinDisplayContext(hwnd uintptr, x, y int32) {
	winUI.mu.Lock()
	s := winUI.sess
	tabs := winUI.displayTabs
	visible := len(visibleWinDisplays(tabs))
	var hit barItem
	for _, item := range winUI.barItems {
		if item.display != nil && ptInRect(item.rect, x, y) {
			hit = item
			break
		}
	}
	winUI.mu.Unlock()
	if s == nil || hit.display == nil {
		return
	}
	tab := *hit.display
	const open, stop, mode, remove = 1, 2, 3, 4
	items := []winMenuItem{{Header: true, Label: tab.Name}}
	if busy := s.displayBusy(); busy != "" {
		items = append(items, winMenuItem{Header: true, Label: busy})
	}
	if len(tabs) > 1 {
		items = append(items, winMenuItem{Label: Localized("在新窗口打开", "Open in new window"), Cmd: open})
	}
	if visible > 1 {
		items = append(items, winMenuItem{Label: Localized("停止观看此屏幕", "Stop viewing this display"), Cmd: stop})
	}
	if !s.ViewOnly() && s.displayBusy() == "" && tab.Managed && s.RemoteOS() == "windows" {
		if len(tab.Modes) != 0 {
			items = append(items, winMenuItem{Label: Localized("调整分辨率与刷新率", "Change resolution and refresh rate"), Cmd: mode})
		}
		if tab.Virtual && tab.Removable && len(tabs) > 1 {
			items = append(items, winMenuItem{Separator: true}, winMenuItem{Label: Localized("移除副屏", "Remove display"), Danger: true, Cmd: remove})
		}
	}
	if !slices.ContainsFunc(items, func(item winMenuItem) bool { return item.Cmd != 0 }) {
		return
	}
	switch pickWinMenu(hwnd, hit.rect, items) {
	case open:
		go s.detachWinDisplay(hwnd, tab.ID)
	case stop:
		stopWinDisplay(s, tab.ID)
	case mode:
		changeWinDisplayMode(hwnd, s, hit.rect, tab)
	case remove:
		confirmWinDisplayRemoval(hwnd, s, tab)
	}
}
