package viewer

// NativeShortcut pairs a localized action with its display keys and wire value.
type NativeShortcut struct {
	Title string
	Hint  string
	Combo string
}

// NativeShortcuts uses the host's keys, independently of the local OS.
func (s *Session) NativeShortcuts() []NativeShortcut {
	if s == nil {
		return nil
	}
	active := s.routed()
	if active.viewOnly.Load() || active.fixedShare.Load() {
		return nil
	}
	switch active.RemoteOS() {
	case "darwin", "macos":
		return []NativeShortcut{
			{Localized("聚焦搜索", "Spotlight"), "⌘+Space", "Cmd+Space"},
			{Localized("切换应用", "Switch apps"), "⌘+Tab", "Cmd+Tab"},
			{Localized("强制退出", "Force quit"), "⌘+⌥+Esc", "Cmd+Option+Esc"},
			{Localized("锁定屏幕", "Lock screen"), "⌃+⌘+Q", "Ctrl+Cmd+Q"},
			{Localized("区域截屏", "Capture area"), "⌘+⇧+4", "Cmd+Shift+4"},
			{Localized("隐藏窗口", "Hide window"), "⌘+H", "Cmd+H"},
		}
	case "linux":
		return []NativeShortcut{
			{Localized("应用概览", "App overview"), "Super", "Super"},
			{Localized("显示桌面", "Show desktop"), "Super+D", "Super+D"},
			{Localized("切换窗口", "Switch windows"), "Alt+Tab", "Alt+Tab"},
			{Localized("打开终端", "Open terminal"), "Ctrl+Alt+T", "Ctrl+Alt+T"},
			{Localized("截屏", "Capture screen"), "PrintScreen", "PrintScreen"},
		}
	case "windows":
		var items []NativeShortcut
		if active.canSendCAD.Load() {
			items = append(items, NativeShortcut{Localized("安全界面", "Security screen"), "Ctrl+Alt+Del", "Ctrl+Alt+Del"})
		}
		return append(items,
			NativeShortcut{Localized("任务管理器", "Task Manager"), "Ctrl+Shift+Esc", "Ctrl+Shift+Esc"},
			NativeShortcut{Localized("开始菜单", "Start menu"), "Win", "Win"},
			NativeShortcut{Localized("显示桌面", "Show desktop"), "Win+D", "Win+D"},
			NativeShortcut{Localized("切换窗口", "Switch windows"), "Alt+Tab", "Alt+Tab"},
			NativeShortcut{Localized("截屏", "Capture screen"), "PrintScreen", "PrintScreen"},
		)
	}
	return nil
}

// SendNativeShortcut rechecks the chosen combo after the menu closes. A
// capability change can remove Ctrl+Alt+Del and shift every following row.
func (s *Session) SendNativeShortcut(combo string) {
	for _, item := range s.NativeShortcuts() {
		if item.Combo == combo {
			s.SendShortcut(combo)
			return
		}
	}
}
