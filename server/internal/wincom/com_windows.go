//go:build windows

// Package wincom shares the 64-bit COM ABI across Windows capture, playback,
// Media Foundation codecs, WASAPI and Direct2D. Callers own their apartment.
package wincom

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32DLL       = windows.NewLazySystemDLL("ole32.dll")
	InitializeEx   = ole32DLL.NewProc("CoInitializeEx")
	TaskMemFree    = ole32DLL.NewProc("CoTaskMemFree")
	Uninitialize   = ole32DLL.NewProc("CoUninitialize")
	CreateInstance = ole32DLL.NewProc("CoCreateInstance")
)

// Initialize enters the multithreaded apartment on the locked OS thread.
// S_FALSE is success and still needs a matching Uninitialize.Call().
func Initialize() error {
	hr, _, _ := InitializeEx.Call(0, 0)
	return CheckHR("CoInitializeEx", hr)
}

func Free(p unsafe.Pointer) { windows.CoTaskMemFree(p) }

func CreateInProc(name string, class, iid *GUID) (*Object, error) {
	var obj *Object
	hr, _, _ := CreateInstance.Call(uintptr(unsafe.Pointer(class)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&obj)))
	if err := CheckHR(name, hr); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, fmt.Errorf("%s returned a nil interface", name)
	}
	return obj, nil
}

type GUID = windows.GUID

type Object struct {
	vtbl *[128]uintptr
}

func CheckHR(name string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s HRESULT=0x%08x", name, uint32(hr))
	}
	return nil
}

func (c *Object) Call(slot int, args ...any) uintptr {
	return c.CallWithABI(slot, 0, args...)
}

func (c *Object) CallWithABI(slot int, trampoline uintptr, args ...any) uintptr {
	var a [16]uintptr
	if len(args) >= len(a) {
		panic(fmt.Sprintf("COM slot %d: %d arguments exceed limit %d", slot, len(args), len(a)-1))
	}
	a[0] = uintptr(unsafe.Pointer(c))
	for i, arg := range args {
		switch v := arg.(type) {
		case unsafe.Pointer:
			a[1+i] = uintptr(v)
		case *Object:
			a[1+i] = uintptr(unsafe.Pointer(v))
		case uintptr:
			a[1+i] = v
		case int:
			a[1+i] = uintptr(v)
		case int32:
			a[1+i] = uintptr(v)
		case uint32:
			a[1+i] = uintptr(v)
		case int64:
			a[1+i] = uintptr(v)
		case uint64:
			a[1+i] = uintptr(v)
		default:
			panic(fmt.Sprintf("unsupported Object.Call arg type %T", arg))
		}
	}
	fn := c.vtbl[slot]
	var r1 uintptr
	if trampoline != 0 {
		r1, _, _ = syscall.SyscallN(trampoline, fn, uintptr(unsafe.Pointer(&a[0])))
	} else {
		// Keep common calls on the fixed-argument path used by capture.
		switch 1 + len(args) {
		case 1:
			r1, _, _ = syscall.SyscallN(fn, a[0])
		case 2:
			r1, _, _ = syscall.SyscallN(fn, a[0], a[1])
		case 3:
			r1, _, _ = syscall.SyscallN(fn, a[0], a[1], a[2])
		case 4:
			r1, _, _ = syscall.SyscallN(fn, a[0], a[1], a[2], a[3])
		case 5:
			r1, _, _ = syscall.SyscallN(fn, a[0], a[1], a[2], a[3], a[4])
		case 6:
			r1, _, _ = syscall.SyscallN(fn, a[0], a[1], a[2], a[3], a[4], a[5])
		case 7:
			r1, _, _ = syscall.SyscallN(fn, a[0], a[1], a[2], a[3], a[4], a[5], a[6])
		default:
			r1, _, _ = syscall.SyscallN(fn, a[:1+len(args)]...)
		}
	}
	runtime.KeepAlive(args)
	runtime.KeepAlive(c)
	return r1
}

func (c *Object) Invoke(name string, slot int, args ...any) error {
	return CheckHR(name, c.Call(slot, args...))
}

func (c *Object) GetObject(name string, slot int, args ...any) (*Object, error) {
	return c.GetObjectWithABI(name, slot, 0, args...)
}

func (c *Object) GetObjectWithABI(name string, slot int, trampoline uintptr, args ...any) (*Object, error) {
	var v *Object
	hr := c.CallWithABI(slot, trampoline, append(args, unsafe.Pointer(&v))...)
	if int32(hr) < 0 || v == nil {
		return nil, fmt.Errorf("%s HRESULT=0x%08x", name, uint32(hr))
	}
	return v, nil
}

func (c *Object) Release() {
	if c != nil {
		c.Call(2)
	}
}

func (c *Object) QueryInterface(iid *GUID) (*Object, error) {
	var out *Object
	hr := c.Call(0, unsafe.Pointer(iid), unsafe.Pointer(&out))
	if int32(hr) < 0 || out == nil {
		return nil, fmt.Errorf("QueryInterface HRESULT=0x%08x", uint32(hr))
	}
	return out, nil
}
