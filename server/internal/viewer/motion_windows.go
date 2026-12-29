//go:build windows

package viewer

import (
	"math"
	"time"
	"unsafe"
)

// All state belongs to the viewer window thread, including nested menu loops.
const motionTimer = 0x5844

var (
	winMotionSetTimer  = user32DLL.NewProc("SetTimer")
	winMotionKillTimer = user32DLL.NewProc("KillTimer")
	winMotionSettings  = user32DLL.NewProc("SystemParametersInfoW")
	motionWindows      = map[uintptr]*windowMotion{}
)

type windowMotion struct {
	colors                 map[int]colorTransition
	until, opened, pressed time.Time
	pressID                int
	alpha                  uintptr
	barHeight              int32
	running                bool
	reduced                bool
}

func motionFor(hwnd uintptr) *windowMotion {
	m := motionWindows[hwnd]
	if m == nil {
		m = &windowMotion{colors: make(map[int]colorTransition)}
		m.readPreference()
		motionWindows[hwnd] = m
	}
	return m
}

func (m *windowMotion) readPreference() {
	var enabled int32
	ok, _, _ := winMotionSettings.Call(0x1042, 0, uintptr(unsafe.Pointer(&enabled)), 0) // SPI_GETCLIENTAREAANIMATION
	m.reduced = ok != 0 && enabled == 0
}

func (m *windowMotion) run(hwnd uintptr, until time.Time) bool {
	if m.reduced {
		return false
	}
	if until.After(m.until) {
		m.until = until
	}
	if !m.running {
		id, _, _ := winMotionSetTimer.Call(hwnd, motionTimer, 16, 0)
		m.running = id != 0
	}
	return m.running
}

func fadeWinPanel(hwnd, alpha uintptr) {
	if hwnd == 0 {
		return
	}
	m := motionFor(hwnd)
	m.opened, m.alpha = time.Now(), alpha
	if m.run(hwnd, m.opened.Add(motionPanelMS*time.Millisecond)) {
		procSetLayeredWindowAttributes.Call(hwnd, 0, 1, lwaAlpha)
	} else {
		procSetLayeredWindowAttributes.Call(hwnd, 0, alpha, lwaAlpha)
	}
}

func pressWinControl(hwnd uintptr, id int) {
	m := motionFor(hwnd)
	m.pressed, m.pressID = time.Now(), id
	if !m.run(hwnd, m.pressed.Add(motionPressMS*time.Millisecond)) {
		m.pressed = time.Time{}
	}
}

// Only the painted bounds change. Input always uses the original rectangle.
func pressedWinRect(hwnd uintptr, id int, r winRect) winRect {
	m := motionFor(hwnd)
	if m.pressed.IsZero() || !m.running || id != m.pressID || m.reduced {
		return r
	}
	t := time.Since(m.pressed)
	down := motionPressMS * 35 / 100
	f := easedProgress(t, down)
	if t > time.Duration(down)*time.Millisecond {
		f = 1 - easedProgress(t-time.Duration(down)*time.Millisecond, motionPressMS-down)
	}
	d := int32(math.Round(f * math.Max(1, float64(r.Right-r.Left)*(1-motionPressedScale)/2)))
	r.Left += d
	r.Right -= d
	r.Top += d
	r.Bottom -= d
	return r
}

func winControlColor(hwnd uintptr, id int, target uintptr) uintptr {
	m := motionFor(hwnd)
	now := time.Now()
	c, ok := m.colors[id]
	if !ok || m.reduced {
		m.colors[id] = colorTransition{from: target, to: target}
		return target
	}
	if target != c.to {
		c = colorTransition{now, c.at(now), target}
		if !m.run(hwnd, now.Add(motionControlMS*time.Millisecond)) {
			c.from = target
		}
		m.colors[id] = c
	}
	return c.at(now)
}

func handleMotionEvent(hwnd, msg, wParam uintptr) bool {
	switch msg {
	case wmDestroy:
		delete(motionWindows, hwnd)
	case wmSettingChange:
		if m := motionWindows[hwnd]; m != nil {
			m.readPreference()
		}
	case 0x0113: // WM_TIMER
		if wParam != motionTimer {
			return false
		}
		m := motionWindows[hwnd]
		if m == nil || !m.running {
			return true
		}
		now := time.Now()
		if !m.opened.IsZero() {
			p := easedProgress(now.Sub(m.opened), motionPanelMS)
			if m.reduced {
				p = 1
			}
			procSetLayeredWindowAttributes.Call(hwnd, 0, uintptr(math.Max(1, p*float64(m.alpha))), lwaAlpha)
			if p >= 1 {
				m.opened = time.Time{}
			}
		}
		repaintPress := !m.pressed.IsZero()
		if repaintPress && (m.reduced || now.Sub(m.pressed) >= motionPressMS*time.Millisecond) {
			m.pressed = time.Time{}
		}
		if m.reduced || !now.Before(m.until) {
			winMotionKillTimer.Call(hwnd, motionTimer)
			m.running = false
		}
		if m.barHeight > 0 {
			var r winRect
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
			r.Bottom = m.barHeight
			procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(&r)), 0)
		} else if repaintPress || len(m.colors) > 0 {
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return true
	}
	return false
}
