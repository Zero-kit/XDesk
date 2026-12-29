package viewer

import (
	"time"

	"xdesk/server/internal/viewer/display"
)

func displayLabels() display.Labels {
	return display.Labels{Primary: Localized("主屏", "Primary"), Virtual: Localized("虚拟屏", "Virtual"), Open: Localized("（", " ("), Close: Localized("）", ")")}
}

func (s *Session) requestDisplayOperation(kind string, id uint32, mode DisplayMode, refresh func()) bool {
	return s.requestDisplayOperationWithTimeout(kind, id, mode, refresh, 45*time.Second)
}

func (s *Session) requestDisplayOperationWithTimeout(kind string, id uint32, mode DisplayMode, refresh func(), timeout time.Duration) bool {
	s = s.routed()
	if s.ViewOnly() {
		return false
	}
	s.lifecycleMu.Lock()
	if s.closing.Load() {
		s.lifecycleMu.Unlock()
		return false
	}
	op := s.displayOps.Begin(kind, refresh)
	s.lifecycleMu.Unlock()
	if op == nil {
		return false
	}
	if refresh != nil {
		refresh()
	}
	if !s.sendControlPacket(op.Packet(id, mode)) {
		if op.Finish() {
			s.notifyTransientStatus(Localized("显示器请求发送失败，请检查连接", "Could not send the display request. Check the connection."), 4*time.Second)
		}
		return false
	}
	op.Arm(timeout, func() {
		s.notifyTransientStatus(Localized("显示器操作超时", "Display operation timed out"), 4*time.Second)
	})
	return true
}

// ChangeWirelessDisplay is used by the mobile bindings. The host validates the
// requested mode, ownership and the remaining display topology.
func (s *Session) ChangeWirelessDisplay(command string, id uint32, mode DisplayMode) bool {
	if active := s.routed(); active != s {
		return active.ChangeWirelessDisplay(command, id, mode)
	}
	return s.requestDisplayOperationWithTimeout(command, id, mode, nil, 15*time.Second)
}

func (s *Session) DisplayOperationPending() bool { return s.routed().displayOps.Pending() != "" }

func (s *Session) displayBusy() string {
	if s == nil {
		return ""
	}
	switch s.routed().displayOps.Pending() {
	case "":
		return ""
	case "display.extend":
		return Localized("正在创建无线副屏…", "Adding wireless display…")
	case "display.mode":
		return Localized("正在应用显示模式…", "Applying display mode…")
	default:
		return Localized("正在移除无线副屏…", "Removing wireless display…")
	}
}
