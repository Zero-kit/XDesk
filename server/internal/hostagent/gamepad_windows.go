//go:build windows

package hostagent

import (
	"log"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// xusbReport matches ViGEm XUSB_REPORT (12 bytes packed).
type xusbReport struct {
	Buttons      uint16
	LeftTrigger  uint8
	RightTrigger uint8
	ThumbLX      int16
	ThumbLY      int16
	ThumbRX      int16
	ThumbRY      int16
}

var (
	vigemOnce     sync.Once
	vigemDLL      *syscall.LazyDLL
	vigemAlloc    *syscall.LazyProc
	vigemConn     *syscall.LazyProc
	vigemDiscon   *syscall.LazyProc
	vigemFree     *syscall.LazyProc
	vigemTAlloc   *syscall.LazyProc
	vigemTAdd     *syscall.LazyProc
	vigemTRem     *syscall.LazyProc
	vigemTFree    *syscall.LazyProc
	vigemTUpd     *syscall.LazyProc
	vigemRegNotif *syscall.LazyProc
	vigemUnregNot *syscall.LazyProc
	vigemReady    bool

	gamepadMu       sync.Mutex
	vigemClient     uintptr
	vigemTargets    = map[int]uintptr{}
	vigemNotifyReg  = map[int]bool{}
	vigemWarnOnce   sync.Once
	vigemNotifyCB   uintptr
	rumbleMu        sync.RWMutex
	rumbleHandler   func(index int, large, small uint8)
	notifyToken     [4]uintptr
	nextToken       uintptr
	retryAfter      [4]time.Time
	lastRumbleState [4][2]uint8
)

// SetGamepadRumbleHandler registers a callback invoked when a virtual controller receives vibration feedback.
func SetGamepadRumbleHandler(fn func(index int, large, small uint8)) {
	rumbleMu.Lock()
	rumbleHandler = fn
	rumbleMu.Unlock()
}

func vigemX360Notify(_, _, largeMotor, smallMotor, _, userData uintptr) uintptr {
	idx := int(userData & 3)
	if userData == 0 {
		return 0
	}
	large := uint8(largeMotor)
	small := uint8(smallMotor)

	rumbleMu.Lock()
	defer rumbleMu.Unlock()
	if notifyToken[idx] != userData {
		return 0
	}
	prev := lastRumbleState[idx]
	if prev[0] == large && prev[1] == small {
		return 0
	}
	lastRumbleState[idx] = [2]uint8{large, small}
	fn := rumbleHandler

	if fn != nil {
		// The router coalesces callbacks without blocking on network I/O.
		fn(idx, large, small)
	}
	return 0
}

func initViGEm() bool {
	vigemOnce.Do(func() {
		vigemDLL = syscall.NewLazyDLL("ViGEmClient.dll")
		if vigemDLL.Load() != nil {
			return
		}
		vigemAlloc = vigemDLL.NewProc("vigem_alloc")
		vigemConn = vigemDLL.NewProc("vigem_connect")
		vigemDiscon = vigemDLL.NewProc("vigem_disconnect")
		vigemFree = vigemDLL.NewProc("vigem_free")
		vigemTAlloc = vigemDLL.NewProc("vigem_target_x360_alloc")
		vigemTAdd = vigemDLL.NewProc("vigem_target_add")
		vigemTRem = vigemDLL.NewProc("vigem_target_remove")
		vigemTFree = vigemDLL.NewProc("vigem_target_free")
		vigemTUpd = vigemDLL.NewProc("vigem_target_x360_update")
		for _, p := range []*syscall.LazyProc{vigemAlloc, vigemConn, vigemDiscon, vigemFree, vigemTAlloc, vigemTAdd, vigemTRem, vigemTFree, vigemTUpd} {
			if p.Find() != nil {
				return
			}
		}
		reg := vigemDLL.NewProc("vigem_target_x360_register_notification")
		unreg := vigemDLL.NewProc("vigem_target_x360_unregister_notification")
		if reg.Find() == nil && unreg.Find() == nil {
			vigemRegNotif = reg
			vigemUnregNot = unreg
			vigemNotifyCB = syscall.NewCallback(vigemX360Notify)
		}
		vigemReady = true
	})
	return vigemReady
}

// injectGamepadState updates a virtual Xbox 360 controller via ViGEmBus when installed.
func injectGamepadState(index int, buttons uint16, lt, rt uint8, lx, ly, rx, ry int16) string {
	if index < 0 || index > 3 {
		return "gamepad_windows"
	}
	if !initViGEm() {
		vigemWarnOnce.Do(func() {
			log.Printf("[gamepad] ViGEmClient.dll not found; install ViGEmBus driver for Windows virtual gamepad support")
		})
		return "gamepad_windows"
	}
	gamepadMu.Lock()
	defer gamepadMu.Unlock()
	if !retryAfter[index].IsZero() && time.Now().Before(retryAfter[index]) {
		return "gamepad_windows"
	}
	unavailable := func() string {
		retryAfter[index] = time.Now().Add(2 * time.Second)
		return "gamepad_windows"
	}
	if vigemClient == 0 {
		c, _, _ := vigemAlloc.Call()
		if c == 0 {
			return unavailable()
		}
		// VIGEM_ERROR_NONE = 0x20000000
		res, _, _ := vigemConn.Call(c)
		if uint32(res) != 0x20000000 {
			vigemFree.Call(c)
			return unavailable()
		}
		vigemClient = c
	}
	tgt := vigemTargets[index]
	if tgt == 0 {
		t, _, _ := vigemTAlloc.Call()
		if t == 0 {
			return unavailable()
		}
		res, _, _ := vigemTAdd.Call(vigemClient, t)
		if uint32(res) != 0x20000000 {
			vigemTFree.Call(t)
			return unavailable()
		}
		if vigemRegNotif != nil && vigemNotifyCB != 0 {
			// A late callback for a removed device cannot target its replacement.
			rumbleMu.Lock()
			nextToken += 4
			if nextToken == 0 {
				nextToken = 4
			}
			token := nextToken | uintptr(index)
			notifyToken[index] = token
			rumbleMu.Unlock()
			if nres, _, _ := vigemRegNotif.Call(vigemClient, t, vigemNotifyCB, token); uint32(nres) == 0x20000000 {
				vigemNotifyReg[index] = true
			}
		}
		vigemTargets[index] = t
		tgt = t
		log.Printf("[gamepad] virtual Xbox 360 controller #%d connected via ViGEmBus", index)
	}
	rep := xusbReport{
		Buttons:      buttons,
		LeftTrigger:  lt,
		RightTrigger: rt,
		ThumbLX:      lx,
		ThumbLY:      ly,
		ThumbRX:      rx,
		ThumbRY:      ry,
	}
	if res, _, _ := vigemTUpd.Call(vigemClient, tgt, uintptr(unsafe.Pointer(&rep))); uint32(res) != 0x20000000 {
		releaseWinGamepadLocked(index)
		return unavailable()
	}
	retryAfter[index] = time.Time{}
	return ""
}

func (*Agent) openGamepad(_ *peerSession, index int) (hostPad, string) {
	return platformPad{index: index, release: releaseWinGamepad}, ""
}
func releaseWinGamepad(index int) {
	gamepadMu.Lock()
	defer gamepadMu.Unlock()
	releaseWinGamepadLocked(index)
}

func releaseWinGamepadLocked(idx int) {
	retryAfter[idx] = time.Time{}
	if tgt := vigemTargets[idx]; tgt != 0 {
		rumbleMu.Lock()
		notifyToken[idx] = 0
		lastRumbleState[idx] = [2]uint8{}
		rumbleMu.Unlock()
		if vigemNotifyReg[idx] && vigemUnregNot != nil {
			vigemUnregNot.Call(tgt)
		}
		delete(vigemNotifyReg, idx)
		vigemTRem.Call(vigemClient, tgt)
		vigemTFree.Call(tgt)
		delete(vigemTargets, idx)
	}
}

// ReleaseGamepads disconnects all virtual controllers on session teardown.
func ReleaseGamepads() {
	gamepadMu.Lock()
	defer gamepadMu.Unlock()
	if vigemClient == 0 {
		return
	}
	for idx := range vigemTargets {
		releaseWinGamepadLocked(idx)
	}
	vigemDiscon.Call(vigemClient)
	vigemFree.Call(vigemClient)
	vigemClient = 0

	rumbleMu.Lock()
	lastRumbleState = [4][2]uint8{}
	rumbleMu.Unlock()
}
