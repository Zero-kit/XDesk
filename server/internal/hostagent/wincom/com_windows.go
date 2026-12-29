// Package wincom shares the Windows 64-bit COM ABI between video capture
// and WASAPI. Callers own their apartment and each returned interface.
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

type Object struct {
	vtbl *[128]uintptr
}

func (c *Object) Call(slot int, args ...any) uintptr {
	var a [16]uintptr
	if len(args) >= len(a) {
		panic(fmt.Sprintf("COM slot %d got %d arguments, maximum %d", slot, len(args), len(a)-1))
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
	var r1 uintptr
	switch 1 + len(args) {
	case 1:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0])
	case 2:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1])
	case 3:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1], a[2])
	case 4:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1], a[2], a[3])
	case 5:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1], a[2], a[3], a[4])
	case 6:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1], a[2], a[3], a[4], a[5])
	case 7:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[0], a[1], a[2], a[3], a[4], a[5], a[6])
	default:
		r1, _, _ = syscall.SyscallN(c.vtbl[slot], a[:1+len(args)]...)
	}
	runtime.KeepAlive(args)
	return r1
}

func (c *Object) Release() {
	if c != nil {
		c.Call(2)
	}
}

func (c *Object) QueryInterface(iid *windows.GUID) (*Object, error) {
	var out *Object
	hr := c.Call(0, unsafe.Pointer(iid), unsafe.Pointer(&out))
	if int32(hr) < 0 || out == nil {
		return nil, fmt.Errorf("QueryInterface hr=0x%08x", uint32(hr))
	}
	return out, nil
}

func CheckHR(name string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s HRESULT=0x%08x", name, uint32(hr))
	}
	return nil
}
func (c *Object) Invoke(name string, slot int, args ...any) error {
	return CheckHR(name, c.Call(slot, args...))
}
func (c *Object) GetObject(name string, slot int, args ...any) (*Object, error) {
	var v *Object
	hr := c.Call(slot, append(args, unsafe.Pointer(&v))...)
	if int32(hr) < 0 || v == nil {
		return nil, fmt.Errorf("%s HRESULT=0x%08x", name, uint32(hr))
	}
	return v, nil
}
