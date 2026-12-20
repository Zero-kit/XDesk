//go:build windows

package hostagent

import (
	"log"
	"sync"
	"syscall"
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

	gamepadMu        sync.Mutex
	vigemClient      uintptr
	vigemTargets     = map[int]uintptr{}
	vigemNotifyReg   = map[int]bool{}
	vigemWarnOnce    sync.Once
	vigemNotifyCB    uintptr
	rumbleMu        sync.RWMutex
	rumbleHandler   func(index int, large, small uint8)
	noticeHandler   func(msg string)
	lastRumbleState [4][2]uint8
)

// SetGamepadRumbleHandler registers a callback invoked when a virtual controller receives vibration feedback.
func SetGamepadRumbleHandler(fn func(index int, large, small uint8)) {
	rumbleMu.Lock()
	rumbleHandler = fn
	rumbleMu.Unlock()
}

// SetGamepadNoticeHandler registers a callback invoked once when virtual gamepad support is unavailable.
func SetGamepadNoticeHandler(fn func(msg string)) {
	rumbleMu.Lock()
	noticeHandler = fn
	rumbleMu.Unlock()
}

func vigemX360Notify(_, _, largeMotor, smallMotor, _, userData uintptr) uintptr {
	idx := int(userData)
	if idx < 0 || idx > 3 {
		return 0
	}
	large := uint8(largeMotor)
	small := uint8(smallMotor)

	rumbleMu.Lock()
	prev := lastRumbleState[idx]
	if prev[0] == large && prev[1] == small {
		rumbleMu.Unlock()
		return 0
	}
	lastRumbleState[idx] = [2]uint8{large, small}
	fn := rumbleHandler
	rumbleMu.Unlock()

	if fn != nil {
		// Dispatch asynchronously so we never block ViGEmBus notification threads.
		go fn(idx, large, small)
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

// InjectGamepadState updates a virtual Xbox 360 controller via ViGEmBus when installed.
func InjectGamepadState(index int, buttons uint16, lt, rt uint8, lx, ly, rx, ry int16) {
	if index < 0 || index > 3 {
		return
	}
	if !initViGEm() {
		vigemWarnOnce.Do(func() {
			log.Printf("[gamepad] ViGEmClient.dll not found; install ViGEmBus driver for Windows virtual gamepad support")
			rumbleMu.RLock()
			fn := noticeHandler
			rumbleMu.RUnlock()
			if fn != nil {
				go fn("被控端未安装 ViGEmBus 驱动，远程手柄暂不可用")
			}
		})
		return
	}
	gamepadMu.Lock()
	defer gamepadMu.Unlock()
	if vigemClient == 0 {
		c, _, _ := vigemAlloc.Call()
		if c == 0 {
			return
		}
		// VIGEM_ERROR_NONE = 0x20000000
		res, _, _ := vigemConn.Call(c)
		if uint32(res) != 0x20000000 {
			vigemFree.Call(c)
			return
		}
		vigemClient = c
	}
	tgt := vigemTargets[index]
	if tgt == 0 {
		t, _, _ := vigemTAlloc.Call()
		if t == 0 {
			return
		}
		res, _, _ := vigemTAdd.Call(vigemClient, t)
		if uint32(res) != 0x20000000 {
			vigemTFree.Call(t)
			return
		}
		if vigemRegNotif != nil && vigemNotifyCB != 0 {
			if nres, _, _ := vigemRegNotif.Call(vigemClient, t, vigemNotifyCB, uintptr(index)); uint32(nres) == 0x20000000 {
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
	vigemTUpd.Call(vigemClient, tgt, uintptr(unsafe.Pointer(&rep)))
}

// ReleaseGamepads disconnects all virtual controllers on session teardown.
func ReleaseGamepads() {
	gamepadMu.Lock()
	defer gamepadMu.Unlock()
	if vigemClient == 0 {
		return
	}
	for idx, tgt := range vigemTargets {
		if tgt != 0 {
			if vigemNotifyReg[idx] && vigemUnregNot != nil {
				vigemUnregNot.Call(tgt)
			}
			delete(vigemNotifyReg, idx)
			vigemTRem.Call(vigemClient, tgt)
			vigemTFree.Call(tgt)
		}
		delete(vigemTargets, idx)
	}
	vigemDiscon.Call(vigemClient)
	vigemFree.Call(vigemClient)
	vigemClient = 0

	rumbleMu.Lock()
	lastRumbleState = [4][2]uint8{}
	rumbleMu.Unlock()
}
