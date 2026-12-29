package capture

import (
	"context"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"xdesk/server/internal/wincom"
	"xdesk/server/internal/winvideo"
)

// ResolveOutput maps DXGI geometry to a host identity, including owned virtual outputs.
type ResolveOutput func(winvideo.OutputDesc) (DisplayInfo, int, error)

// Desktop supplies a fresh mapping between physical DXGI outputs and
// managed virtual displays for every probe, even after a desktop switch.
type Desktop struct {
	Transitioning func() bool
	Resolve       func() ResolveOutput
}
type desktopKey struct{}

func WithDesktop(ctx context.Context, d Desktop) context.Context {
	return context.WithValue(ctx, desktopKey{}, d)
}
func desktop(ctx context.Context) Desktop { return ctx.Value(desktopKey{}).(Desktop) }
func Outputs(resolve ResolveOutput, visit func(Output)) error {
	return walkOutputs(resolve, func(d Output, _, _ *wincom.Object) bool { visit(d); return false })
}

type Output struct {
	DisplayInfo
	Left, Top                int
	adapter, index, rotation int
	Device                   string
	monitor                  uintptr
	vendor                   uint32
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
func walkOutputs(resolve ResolveOutput, visit func(Output, *wincom.Object, *wincom.Object) bool) error {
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
				info, rotation, err := resolve(d)
				if err != nil {
					o.Release()
					a.Release()
					return err
				}
				if visit(Output{info, int(d.Left), int(d.Top), i, j, rotation, strings.ToUpper(name), d.Monitor, 0}, a, o) {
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

func findOutput(ctx context.Context, id uint32, owner *desktopGPU) (Output, error) {
	var selected Output
	err := walkOutputs(desktop(ctx).Resolve(), func(d Output, a, o *wincom.Object) bool {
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
