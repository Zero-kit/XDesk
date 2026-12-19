package hostagent

import (
	"fmt"
	"hash/crc32"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"
)

type winOutput struct {
	DisplayInfo
	left, top                int
	adapter, index, rotation int
}

var outputCache atomic.Pointer[map[uint32]winOutput]

// Enumerate actual attached DXGI outputs. Device names stay independent of
// adapter enumeration order. A zero ID always requests the current primary.
func walkOutputs(visit func(winOutput, *comObj, *comObj) bool) error {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return fmt.Errorf("DXGI requires a 64-bit host")
	}
	if err := procFactory.Find(); err != nil {
		return err
	}
	procSetProcessDPIAware.Call()
	var f *comObj
	hr, _, _ := procFactory.Call(uintptr(unsafe.Pointer(&iidFactory)), uintptr(unsafe.Pointer(&f)))
	if err := checkHR("CreateDXGIFactory1", hr); err != nil {
		return err
	}
	defer f.release()
	for i := 0; ; i++ {
		a, e := f.object("EnumAdapters", 7, i)
		if e != nil {
			return nil
		}
		for j := 0; ; j++ {
			o, e := a.object("EnumOutputs", 7, j)
			if e != nil {
				break
			}
			var d outputDesc
			if int32(o.call(7, unsafe.Pointer(&d))) >= 0 && d.Attached != 0 && d.Right > d.Left && d.Bottom > d.Top {
				name := syscall.UTF16ToString(d.Name[:])
				id := crc32.ChecksumIEEE([]byte(name))
				if id == 0 {
					id = 1
				}
				main := d.Left == 0 && d.Top == 0
				label := name
				if main {
					label = "主显示器"
				} else {
					label = fmt.Sprintf("显示器 %s", strings.TrimPrefix(name, `\\.\DISPLAY`))
				}
				var dm devModeW
				dm.DmSize = uint16(unsafe.Sizeof(dm))
				hz, rotation := 0, 0
				if ok, _, _ := procEnumDisplaySettings.Call(uintptr(unsafe.Pointer(&d.Name[0])), ^uintptr(0), uintptr(unsafe.Pointer(&dm))); ok != 0 {
					hz = int(dm.DmDisplayFrequency)
					rotation = rotationDegreesForDisplayOrientation(dm.DmDisplayOrientation)
				} else if d.Rotation >= 1 && d.Rotation <= 4 {
					rotation = int(d.Rotation-1) * 90
				}
				info := DisplayInfo{ID: id, Name: label, IsMain: main, Width: int(d.Right - d.Left), Height: int(d.Bottom - d.Top), RefreshRate: hz}
				if visit(winOutput{info, int(d.Left), int(d.Top), i, j, rotation}, a, o) {
					o.release()
					a.release()
					return nil
				}
			}
			o.release()
		}
		a.release()
	}
}

func ListDisplays() []DisplayInfo {
	var list []DisplayInfo
	cache := make(map[uint32]winOutput)
	_ = walkOutputs(func(d winOutput, _, _ *comObj) bool {
		list = append(list, d.DisplayInfo)
		cache[d.ID] = d
		if d.IsMain {
			cache[0] = d
		}
		return false
	})
	outputCache.Store(&cache)
	return list
}

func findOutput(id uint32, owner *desktopGPU) (winOutput, error) {
	var selected winOutput
	err := walkOutputs(func(d winOutput, a, o *comObj) bool {
		if d.ID != id && !(id == 0 && d.IsMain) {
			return false
		}
		selected = d
		if owner != nil {
			a.call(1)
			o.call(1)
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
	}
	d, ok := (*cache)[id]
	if !ok {
		return
	}
	metric := func(n uintptr) int { v, _, _ := procGetSystemMetrics.Call(n); return int(int32(v)) }
	x := absoluteAxis(nx, d.left, d.Width, metric(76), metric(78))
	y := absoluteAxis(ny, d.top, d.Height, metric(77), metric(79))
	const virtualDesk = 0x4000
	in := mouseInputStruct{Type: inputMouse, Mi: mouseInput{Dx: x, Dy: y, DwFlags: mouseEventMove | mouseEventAbsolute | virtualDesk}}
	withInputDesktop(func() {
		procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	})
}
