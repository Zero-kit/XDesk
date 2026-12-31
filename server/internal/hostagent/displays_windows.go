package hostagent

import (
	"context"
	"fmt"
	"hash/crc32"
	"image"
	"log"
	"runtime"
	"sort"
	"sync/atomic"
	"syscall"
	"unsafe"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/winservice"
	"xdesk/server/internal/winvideo"

	"golang.org/x/sys/windows"
)

type winDisplayTopology struct {
	outputs map[uint32]capture.Output
	bounds  image.Rectangle
}

var outputCache atomic.Pointer[winDisplayTopology]

func init() {
	platformDisplayRequest = holdWindowsDisplay
	// Apply the default before any capture, pointer or overlay API runs.
	setContext := user32.NewProc("SetProcessDpiAwarenessContext")
	if setContext.Find() == nil {
		ok, _, err := setContext.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4)
		if ok != 0 || err == windows.ERROR_ACCESS_DENIED {
			return
		}
	}
	setAwareness := windows.NewLazySystemDLL("shcore.dll").NewProc("SetProcessDpiAwareness")
	if setAwareness.Find() == nil {
		hr, _, _ := setAwareness.Call(2)                 // PROCESS_PER_MONITOR_DPI_AWARE
		if uint32(hr) == 0 || uint32(hr) == 0x80070005 { // E_ACCESSDENIED
			return
		}
	}
	legacy := user32.NewProc("SetProcessDPIAware")
	if legacy.Find() == nil {
		legacy.Call()
	}
}

// SetThreadExecutionState is thread-local. Share a single pinned thread
// across active physical captures and restore its previous state on exit.
func holdWindowsDisplay() func() {
	const continuous = 0x80000000
	const displayRequired = 0x2
	set := kernel32.NewProc("SetThreadExecutionState")
	if err := set.Find(); err != nil {
		log.Printf("[capture] display power request unavailable: %v", err)
		return nil
	}
	ready, stop, done := make(chan bool), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		previous, _, _ := set.Call(continuous | displayRequired)
		ready <- previous != 0
		if previous != 0 {
			<-stop
			if ok, _, _ := set.Call(continuous | previous); ok == 0 {
				log.Print("[capture] display power restore failed, retiring thread")
				return // Exit locked so the runtime discards the thread.
			}
		}
		runtime.UnlockOSThread()
	}()
	if !<-ready {
		log.Print("[capture] Windows declined display power request")
		return nil
	}
	log.Print("[capture] physical display power request active")
	return func() {
		close(stop)
		<-done
		log.Print("[capture] physical display power request released")
	}
}

func ListDisplays() []DisplayInfo {
	list, _ := displaySnapshot()
	return list
}
func displaySnapshot() ([]DisplayInfo, bool) {
	adapters := windowsAdapters()
	var outputs []capture.Output
	cache := winDisplayTopology{outputs: make(map[uint32]capture.Output)}
	err := capture.Outputs(windowsOutputResolver(adapters, true), func(d capture.Output) {
		outputs = append(outputs, d)
		cache.outputs[d.ID] = d
		cache.bounds = cache.bounds.Union(image.Rect(d.Left, d.Top, d.Left+d.Width, d.Top+d.Height))
		if d.IsMain {
			cache.outputs[0] = d
		}
	})
	names := windowsMonitorNames()
	sort.SliceStable(outputs, func(i, j int) bool {
		a, b := outputs[i], outputs[j]
		if a.IsMain != b.IsMain {
			return a.IsMain
		}
		if a.Left != b.Left {
			return a.Left < b.Left
		}
		if a.Top != b.Top {
			return a.Top < b.Top
		}
		return a.ID < b.ID
	})
	var list []DisplayInfo
	physical := 0
	for _, output := range outputs {
		d := output.DisplayInfo
		if !d.Managed {
			name := names[output.Device]
			if !d.IsVirtual {
				physical++
			}
			switch {
			case name != "":
				d.Name, d.NameEN = name, name
			case d.IsMain:
				d.Name, d.NameEN = "主屏", "Primary display"
			case d.IsVirtual:
				d.Name, d.NameEN = "外部虚拟屏", "External virtual display"
			default:
				d.Name, d.NameEN = fmt.Sprintf("显示器 %d", physical), fmt.Sprintf("Display %d", physical)
			}
		}
		list = append(list, d)
	}
	if err != nil || len(list) != len(adapters) {
		return list, false
	}
	unique := len(cache.outputs)
	if _, ok := cache.outputs[0]; ok {
		unique--
	}
	if unique != len(list) {
		return list, false
	}
	outputCache.Store(&cache)
	return list, true
}

func injectMouseOnDisplay(id uint32, nx, ny float64) {
	cache := outputCache.Load()
	if cache == nil {
		ListDisplays()
		cache = outputCache.Load()
		if cache == nil {
			return
		}
	}
	d, ok := cache.outputs[id]
	if !ok {
		return
	}
	// Normalize against the same physical DXGI snapshot as the output.
	x := absoluteAxis(nx, d.Left, d.Width, cache.bounds.Min.X, cache.bounds.Dx())
	y := absoluteAxis(ny, d.Top, d.Height, cache.bounds.Min.Y, cache.bounds.Dy())
	const virtualDesk = 0x4000
	in := mouseInputStruct{Type: inputMouse, Mi: mouseInput{Dx: x, Dy: y, DwFlags: mouseEventMove | mouseEventAbsolute | virtualDesk}}
	winservice.WithInputDesktop(func() {
		procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	})
}

func windowsOutputResolver(adapters map[uint32]adapterInfo, ownerModeList bool) capture.ResolveOutput {
	return func(d winvideo.OutputDesc) (DisplayInfo, int, error) {
		name := syscall.UTF16ToString(d.Name[:])
		id := crc32.ChecksumIEEE([]byte(name))
		if id == 0 {
			id = 1
		}
		adapter, ok := adapters[id]
		if !ok {
			return DisplayInfo{}, 0, fmt.Errorf("display topology changed during enumeration")
		}
		if adapter.owned {
			id = adapter.ownedID
		}
		main := d.Left == 0 && d.Top == 0
		var dm devModeW
		dm.DmSize = uint16(unsafe.Sizeof(dm))
		hz, rotation := 0, 0
		if ok, _, _ := procEnumDisplaySettings.Call(uintptr(unsafe.Pointer(&d.Name[0])), ^uintptr(0), uintptr(unsafe.Pointer(&dm))); ok != 0 {
			hz = int(dm.DmDisplayFrequency)
			rotation = capture.RotationDegrees(dm.DmDisplayOrientation)
		} else if d.Rotation >= 1 && d.Rotation <= 4 {
			rotation = int(d.Rotation-1) * 90
		}
		info := DisplayInfo{ID: id, IsVirtual: adapter.virtual, Managed: adapter.owned, IsMain: main, Width: int(d.Right - d.Left), Height: int(d.Bottom - d.Top), RefreshRate: hz}
		if adapter.owned && ownerModeList {
			if value, ok := vddDevices.Load(id); ok {
				dev := value.(*virtualDevice)
				info.Name = fmt.Sprintf("虚拟屏 %d", dev.slot)
				info.NameEN = fmt.Sprintf("Virtual %d", dev.slot)
				info.Automatic = dev.automatic
			}
			info.Modes = supportedWindowsModes(adapter.ownedID, d.Name)
		}

		return info, rotation, nil
	}
}
func withCapturePlatform(ctx context.Context, _ *Agent, _ *peerSession) context.Context {
	return capture.WithDesktop(ctx, capture.Desktop{
		Transitioning: displayTransition.Load,
		Resolve:       func() capture.ResolveOutput { return windowsOutputResolver(windowsAdapters(), false) },
	})
}
