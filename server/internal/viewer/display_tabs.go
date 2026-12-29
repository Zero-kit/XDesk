package viewer

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

func (d DisplayTab) marker() string {
	var marker string
	if d.Main {
		marker = "★"
	}
	if d.Virtual {
		marker += "V"
	}
	return marker
}

func (d DisplayTab) tooltip() string {
	parts := []string{d.Name}
	var spec string
	if d.Width > 0 && d.Height > 0 {
		spec = fmt.Sprintf("%d×%d", d.Width, d.Height)
	}
	if d.RefreshRate > 0 {
		if spec != "" {
			spec += "@"
		}
		spec += fmt.Sprintf("%dHz", d.RefreshRate)
	}
	if spec != "" {
		parts = append(parts, spec)
	}
	var badges []string
	if d.Main {
		badges = append(badges, Localized("主屏", "Primary"))
	}
	if d.Virtual {
		badges = append(badges, Localized("虚拟屏", "Virtual"))
	}
	text := strings.Join(parts, " · ")
	if len(badges) > 0 {
		text += Localized("（", " (") + strings.Join(badges, " / ") + Localized("）", ")")
	}
	return text
}

// Managed displays can reuse a slot after removal. Forget any local
// hiding state for outputs that left the host inventory.
func pruneHiddenDisplays(displays []DisplayTab, hidden ...map[uint32]bool) {
	if len(displays) == 0 {
		return
	}
	for _, group := range hidden {
		for id := range group {
			if !slices.ContainsFunc(displays, func(t DisplayTab) bool { return t.ID == id }) {
				delete(group, id)
			}
		}
	}
}

type displayOperation struct {
	id, kind string
	refresh  func()
	timerMu  sync.Mutex
	timer    *time.Timer
}

func (s *Session) requestDisplayOperation(kind string, id uint32, mode DisplayMode, refresh func()) bool {
	return s.requestDisplayOperationWithTimeout(kind, id, mode, refresh, 45*time.Second)
}

func (s *Session) requestDisplayOperationWithTimeout(kind string, id uint32, mode DisplayMode, refresh func(), timeout time.Duration) bool {
	s = s.routed()
	if s.ViewOnly() {
		return false
	}
	op := &displayOperation{id: strconv.FormatUint(s.nextDisplayOperation.Add(1), 10), kind: kind, refresh: refresh}
	s.lifecycleMu.Lock()
	added := !s.closing.Load() && s.displayOperation.CompareAndSwap(nil, op)
	s.lifecycleMu.Unlock()
	if !added {
		return false
	}
	refresh()
	if !s.sendControlPacket(map[string]any{
		"type": kind, "id": op.id, "display_id": id, "add_display": kind == "display.extend",
		"width": mode.Width, "height": mode.Height, "refresh_rate": mode.RefreshRate,
	}) {
		s.finishDisplayOperation(op)
		s.notifyTransientStatus(Localized("显示器请求发送失败，请检查连接", "Could not send the display request. Check the connection."), 4*time.Second)
		return false
	}
	op.timerMu.Lock()
	if s.displayOperation.Load() == op {
		op.timer = time.AfterFunc(timeout, func() {
			if s.finishDisplayOperation(op) {
				s.notifyTransientStatus(Localized("显示器操作超时", "Display operation timed out"), 4*time.Second)
			}
		})
	}
	op.timerMu.Unlock()
	return true
}

// ChangeWirelessDisplay is used by the mobile bindings. The host validates the
// requested mode, ownership and the remaining display topology.
func (s *Session) ChangeWirelessDisplay(command string, id uint32, mode DisplayMode) bool {
	if active := s.routed(); active != s {
		return active.ChangeWirelessDisplay(command, id, mode)
	}
	switch command {
	case "display.extend", "display.mode", "display.remove":
		return s.requestDisplayOperationWithTimeout(command, id, mode, func() {}, 15*time.Second)
	default:
		return false
	}
}

func (s *Session) DisplayOperationPending() bool { return s.routed().displayOperation.Load() != nil }

func (s *Session) finishDisplayOperation(op *displayOperation) bool {
	if op != nil && s.displayOperation.CompareAndSwap(op, nil) {
		op.timerMu.Lock()
		if op.timer != nil {
			op.timer.Stop()
			op.timer = nil
		}
		op.timerMu.Unlock()
		op.refresh()
		return true
	}
	return false
}

func (s *Session) displayBusy() string {
	if s == nil {
		return ""
	}
	op := s.routed().displayOperation.Load()
	if op == nil {
		return ""
	}
	switch op.kind {
	case "display.extend":
		return Localized("正在创建无线副屏…", "Adding wireless display…")
	case "display.mode":
		return Localized("正在应用显示模式…", "Applying display mode…")
	default:
		return Localized("正在移除无线副屏…", "Removing wireless display…")
	}
}
