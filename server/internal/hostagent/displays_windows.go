package hostagent

import (
	"fmt"
	"hash/crc32"
	"image"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"xdesk/server/internal/hostagent/wincom"
	"xdesk/server/internal/hostagent/winservice"

	"golang.org/x/sys/windows"
)

type winOutput struct {
	DisplayInfo
	left, top                int
	adapter, index, rotation int
	device                   string
	monitor                  uintptr
	vendor                   uint32
}

type winDisplayTopology struct {
	outputs map[uint32]winOutput
	bounds  image.Rectangle
}

var outputCache atomic.Pointer[winDisplayTopology]

func init() {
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

// Only DXGI_ERROR_NOT_FOUND signals the end of an enumeration. Treating
// access loss or a device reset as an empty desktop can create a second screen.
func enumDisplayObject(parent *wincom.Object, index int) (*wincom.Object, error) {
	var v *wincom.Object
	hr := uint32(parent.Call(7, index, unsafe.Pointer(&v)))
	if hr == 0x887a0002 {
		return nil, nil
	}
	if int32(hr) < 0 || v == nil {
		return nil, fmt.Errorf("DXGI enumeration HRESULT=0x%08x", hr)
	}
	return v, nil
}

// Enumerate actual attached DXGI outputs. Device names stay independent of
// adapter enumeration order. A zero ID always requests the current primary.
func walkOutputs(adapters map[uint32]adapterInfo, ownerModeList bool, visit func(winOutput, *wincom.Object, *wincom.Object) bool) error {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return fmt.Errorf("DXGI requires a 64-bit host")
	}
	if err := procFactory.Find(); err != nil {
		return err
	}
	var f *wincom.Object
	hr, _, _ := procFactory.Call(uintptr(unsafe.Pointer(&iidFactory)), uintptr(unsafe.Pointer(&f)))
	if err := wincom.CheckHR("CreateDXGIFactory1", hr); err != nil {
		return err
	}
	defer f.Release()
	for i := 0; ; i++ {
		a, e := enumDisplayObject(f, i)
		if e != nil || a == nil {
			return e
		}
		for j := 0; ; j++ {
			o, e := enumDisplayObject(a, j)
			if e != nil {
				a.Release()
				return e
			}
			if o == nil {
				break
			}
			var d outputDesc
			if hr := o.Call(7, unsafe.Pointer(&d)); int32(hr) < 0 {
				o.Release()
				a.Release()
				return fmt.Errorf("DXGI output description HRESULT=0x%08x", uint32(hr))
			}
			if d.Attached != 0 && d.Right > d.Left && d.Bottom > d.Top {
				name := syscall.UTF16ToString(d.Name[:])
				id := crc32.ChecksumIEEE([]byte(name))
				if id == 0 {
					id = 1
				}
				adapter, ok := adapters[id]
				if !ok {
					o.Release()
					a.Release()
					return fmt.Errorf("display topology changed during enumeration")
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
					rotation = rotationDegreesForDisplayOrientation(dm.DmDisplayOrientation)
				} else if d.Rotation >= 1 && d.Rotation <= 4 {
					rotation = int(d.Rotation-1) * 90
				}
				info := DisplayInfo{ID: id, IsVirtual: adapter.virtual, Managed: adapter.owned, IsMain: main, Width: int(d.Right - d.Left), Height: int(d.Bottom - d.Top), RefreshRate: hz}
				if adapter.owned && ownerModeList {
					if value, ok := vddDevices.Load(id); ok {
						dev := value.(*virtualDevice)
						info.Name = fmt.Sprintf("虚拟屏 %d", dev.slot)
						info.NameEN = fmt.Sprintf("Virtual %d", dev.slot)
						info.automatic = dev.automatic
					}
					info.Modes = supportedWindowsModes(adapter.ownedID, d.Name)
				}
				if visit(winOutput{info, int(d.Left), int(d.Top), i, j, rotation, strings.ToUpper(name), d.Monitor, 0}, a, o) {
					o.Release()
					a.Release()
					return nil
				}
			}
			o.Release()
		}
		a.Release()
	}
}

func ListDisplays() []DisplayInfo {
	list, _ := displaySnapshot()
	return list
}
func displaySnapshot() ([]DisplayInfo, bool) {
	adapters := windowsAdapters()
	var outputs []winOutput
	cache := winDisplayTopology{outputs: make(map[uint32]winOutput)}
	err := walkOutputs(adapters, true, func(d winOutput, _, _ *wincom.Object) bool {
		outputs = append(outputs, d)
		cache.outputs[d.ID] = d
		cache.bounds = cache.bounds.Union(image.Rect(d.left, d.top, d.left+d.Width, d.top+d.Height))
		if d.IsMain {
			cache.outputs[0] = d
		}
		return false
	})
	names := windowsMonitorNames()
	sort.SliceStable(outputs, func(i, j int) bool {
		a, b := outputs[i], outputs[j]
		if a.IsMain != b.IsMain {
			return a.IsMain
		}
		if a.left != b.left {
			return a.left < b.left
		}
		if a.top != b.top {
			return a.top < b.top
		}
		return a.ID < b.ID
	})
	var list []DisplayInfo
	physical := 0
	for _, output := range outputs {
		d := output.DisplayInfo
		if !d.Managed {
			name := names[output.device]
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

func findOutput(id uint32, owner *desktopGPU) (winOutput, error) {
	var selected winOutput
	err := walkOutputs(windowsAdapters(), false, func(d winOutput, a, o *wincom.Object) bool {
		if d.ID != id && !(id == 0 && d.IsMain) {
			return false
		}
		selected = d
		if owner == nil {
			var desc adapterDesc
			if int32(a.Call(8, unsafe.Pointer(&desc))) >= 0 {
				selected.vendor = desc.Vendor
			}
		} else {
			a.Call(1)
			o.Call(1)
			owner.keep(a)
			owner.keep(o)
			owner.adapter = a
			owner.output = o
		}
		return true
	})
	if err != nil {
		return selected, err
	}
	if selected.ID == 0 {
		return selected, fmt.Errorf("display %d is no longer attached", id)
	}
	return selected, nil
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
	x := absoluteAxis(nx, d.left, d.Width, cache.bounds.Min.X, cache.bounds.Dx())
	y := absoluteAxis(ny, d.top, d.Height, cache.bounds.Min.Y, cache.bounds.Dy())
	const virtualDesk = 0x4000
	in := mouseInputStruct{Type: inputMouse, Mi: mouseInput{Dx: x, Dy: y, DwFlags: mouseEventMove | mouseEventAbsolute | virtualDesk}}
	winservice.WithInputDesktop(func() {
		procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	})
}
