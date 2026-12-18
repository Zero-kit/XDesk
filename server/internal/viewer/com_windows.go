//go:build windows

package viewer

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	user32DLL      = syscall.NewLazyDLL("user32.dll")
	kernel32DLL    = syscall.NewLazyDLL("kernel32.dll")
	ole32DLL       = syscall.NewLazyDLL("ole32.dll")
	d3d11DLL       = syscall.NewLazyDLL("d3d11.dll")
	dxgiDLL        = syscall.NewLazyDLL("dxgi.dll")
	d3dcompilerDLL = syscall.NewLazyDLL("d3dcompiler_47.dll")
	mfplatDLL      = syscall.NewLazyDLL("mfplat.dll")

	procCoInitializeEx       = ole32DLL.NewProc("CoInitializeEx")
	procCoUninitialize       = ole32DLL.NewProc("CoUninitialize")
	procCoCreateInstance     = ole32DLL.NewProc("CoCreateInstance")
	procCoTaskMemFree        = ole32DLL.NewProc("CoTaskMemFree")
	procD3D11CreateDevice    = d3d11DLL.NewProc("D3D11CreateDevice")
	procD3DCompile           = d3dcompilerDLL.NewProc("D3DCompile")
	procMFStartup            = mfplatDLL.NewProc("MFStartup")
	procMFShutdown           = mfplatDLL.NewProc("MFShutdown")
	procMFTEnum2             = mfplatDLL.NewProc("MFTEnum2")
	procMFCreateMediaType    = mfplatDLL.NewProc("MFCreateMediaType")
	procMFCreateSample       = mfplatDLL.NewProc("MFCreateSample")
	procMFCreateMemoryBuffer = mfplatDLL.NewProc("MFCreateMemoryBuffer")
	procMFCreateDXGIManager  = mfplatDLL.NewProc("MFCreateDXGIDeviceManager")
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	// Direct3D / DXGI IIDs
	iidIDXGIDevice    = guid{0x54ec77fa, 0x1377, 0x44e6, [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}}
	iidIDXGIFactory2  = guid{0x50c83a1c, 0xe072, 0x4c48, [8]byte{0x87, 0xb0, 0x36, 0x30, 0xfa, 0x36, 0xa6, 0xd0}}
	iidID3D11Texture2 = guid{0x6f15aaf2, 0xd208, 0x4e89, [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
	iidMultithread    = guid{0x9b7e4e00, 0x342c, 0x4106, [8]byte{0xa1, 0x9f, 0x4f, 0x27, 0x04, 0xf6, 0x89, 0xf0}}

	// Media Foundation GUIDs
	clsidCMSH264DecoderMFT  = guid{0x62ce7e72, 0x4c71, 0x4d20, [8]byte{0xb1, 0x5d, 0x45, 0x28, 0x31, 0xa8, 0x7d, 0x9d}}
	mfCategoryVideoDecoder  = guid{0xd6c02d4b, 0x6833, 0x45b4, [8]byte{0x97, 0x1a, 0x05, 0xa4, 0xb0, 0x4b, 0xab, 0x91}}
	iidIMFTransform         = guid{0xbf94c121, 0x5b05, 0x4e6f, [8]byte{0x80, 0x00, 0xba, 0x59, 0x89, 0x61, 0x41, 0x4d}}
	iidIMFDXGIBuffer        = guid{0xe7174cfa, 0x1c9e, 0x48b1, [8]byte{0x88, 0x66, 0x62, 0x62, 0x26, 0xbf, 0xc2, 0x58}}
	mfMediaTypeVideo        = guid{0x73646976, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatH264       = guid{0x34363248, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatHEVC       = guid{0x43564548, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatNV12       = guid{0x3231564e, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfMtMajorType           = guid{0x48eba18e, 0xf8c9, 0x4687, [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f}}
	mfMtSubtype             = guid{0xf7e34c9a, 0x42e8, 0x4714, [8]byte{0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5}}
	mfMtFrameSize           = guid{0x1652c33d, 0xd6b2, 0x4012, [8]byte{0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d}}
	mfMtInterlaceMode       = guid{0xe2724bb8, 0xe676, 0x4806, [8]byte{0xb4, 0xb2, 0xa8, 0xd6, 0xef, 0xb4, 0x4c, 0xcd}}
	mfLowLatency            = guid{0x9c27891a, 0xed7a, 0x40e1, [8]byte{0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee}}
	mfTransformAsync        = guid{0xf81a699a, 0x649a, 0x497d, [8]byte{0x8c, 0x73, 0x29, 0xf8, 0xfe, 0xd6, 0xad, 0x7a}}
	mfTransformAsyncUnlock  = guid{0xe5666d6b, 0x3422, 0x4eb6, [8]byte{0xa4, 0x21, 0xda, 0x7d, 0xb1, 0xf8, 0xe2, 0x07}}
	iidIMFMediaEventGen     = guid{0x2cd0bd52, 0xbcd5, 0x4b89, [8]byte{0xb6, 0x2c, 0xea, 0xdc, 0x0c, 0x03, 0x1e, 0x7d}}
	mfSAD3D11Aware          = guid{0x206b4fc8, 0xfcf9, 0x4c51, [8]byte{0xaf, 0xe3, 0x97, 0x64, 0x36, 0x9e, 0x33, 0xa0}}
	mfMtMinDisplayAperture  = guid{0x66758743, 0x7e5f, 0x400d, [8]byte{0x98, 0x0a, 0xaa, 0x85, 0x96, 0xc8, 0x56, 0x96}}
	codecAPILowLatencyMode  = guid{0x9c27891a, 0xed7a, 0x40e1, [8]byte{0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee}}

	// WASAPI GUIDs
	clsidMMDeviceEnumerator = guid{0xbcde0395, 0xe52f, 0x467c, [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	iidMMDeviceEnumerator   = guid{0xa95664d2, 0x9614, 0x4f35, [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	iidAudioClient          = guid{0x1cb9ad4c, 0xdbfa, 0x4c32, [8]byte{0xb1, 0x78, 0xc2, 0xf5, 0x68, 0xa7, 0x03, 0xb2}}
	iidAudioRenderClient    = guid{0xf294acfc, 0x3146, 0x4483, [8]byte{0xa7, 0xbf, 0xad, 0xdc, 0xa7, 0xc2, 0x60, 0xe2}}
)

type comObj struct {
	vtbl *[128]uintptr
}

func checkHR(name string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s HRESULT=0x%08x", name, uint32(hr))
	}
	return nil
}

func (c *comObj) call(slot int, args ...any) uintptr {
	var a [12]uintptr
	a[0] = uintptr(unsafe.Pointer(c))
	for i, arg := range args {
		switch v := arg.(type) {
		case unsafe.Pointer:
			a[1+i] = uintptr(v)
		case *comObj:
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
			panic(fmt.Sprintf("unsupported comObj.call arg type %T", arg))
		}
	}
	r1, _, _ := syscall.SyscallN(c.vtbl[slot], a[:1+len(args)]...)
	runtime.KeepAlive(args)
	return r1
}

func (c *comObj) invoke(name string, slot int, args ...any) error {
	return checkHR(name, c.call(slot, args...))
}

func (c *comObj) object(name string, slot int, args ...any) (*comObj, error) {
	var v *comObj
	hr := c.call(slot, append(args, unsafe.Pointer(&v))...)
	if int32(hr) < 0 || v == nil {
		return nil, fmt.Errorf("%s HRESULT=0x%08x", name, uint32(hr))
	}
	return v, nil
}

func (c *comObj) release() {
	if c != nil {
		c.call(2)
	}
}

func (c *comObj) queryInterface(iid *guid) (*comObj, error) {
	var out *comObj
	hr := c.call(0, unsafe.Pointer(iid), unsafe.Pointer(&out))
	if int32(hr) < 0 || out == nil {
		return nil, fmt.Errorf("QueryInterface HRESULT=0x%08x", uint32(hr))
	}
	return out, nil
}
