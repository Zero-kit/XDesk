//go:build windows

package viewer

import (
	"syscall"

	"xdesk/server/internal/viewer/wincom"
)

var (
	user32DLL      = syscall.NewLazyDLL("user32.dll")
	kernel32DLL    = syscall.NewLazyDLL("kernel32.dll")
	d3d11DLL       = syscall.NewLazyDLL("d3d11.dll")
	d3dcompilerDLL = syscall.NewLazyDLL("d3dcompiler_47.dll")
	mfplatDLL      = syscall.NewLazyDLL("mfplat.dll")

	procD3D11CreateDevice   = d3d11DLL.NewProc("D3D11CreateDevice")
	procD3DCompile          = d3dcompilerDLL.NewProc("D3DCompile")
	procMFStartup           = mfplatDLL.NewProc("MFStartup")
	procMFShutdown          = mfplatDLL.NewProc("MFShutdown")
	procMFCreateDXGIManager = mfplatDLL.NewProc("MFCreateDXGIDeviceManager")
)

var (
	// Direct3D / DXGI IIDs
	iidIDXGIDevice    = wincom.GUID{Data1: 0x54ec77fa, Data2: 0x1377, Data3: 0x44e6, Data4: [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}}
	iidIDXGIFactory2  = wincom.GUID{Data1: 0x50c83a1c, Data2: 0xe072, Data3: 0x4c48, Data4: [8]byte{0x87, 0xb0, 0x36, 0x30, 0xfa, 0x36, 0xa6, 0xd0}}
	iidID3D11Texture2 = wincom.GUID{Data1: 0x6f15aaf2, Data2: 0xd208, Data3: 0x4e89, Data4: [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
	iidMultithread    = wincom.GUID{Data1: 0x9b7e4e00, Data2: 0x342c, Data3: 0x4106, Data4: [8]byte{0xa1, 0x9f, 0x4f, 0x27, 0x04, 0xf6, 0x89, 0xf0}}

	// Media Foundation GUIDs
	iidIMF2DBuffer   = wincom.GUID{Data1: 0x7dc9d5f9, Data2: 0x9ed9, Data3: 0x44ec, Data4: [8]byte{0x9b, 0xbf, 0x06, 0x00, 0xbb, 0x58, 0x9f, 0xbb}}
	iidIMF2DBuffer2  = wincom.GUID{Data1: 0x33ae5ea6, Data2: 0x4316, Data3: 0x436f, Data4: [8]byte{0x8d, 0xdd, 0xd7, 0x3d, 0x22, 0xf8, 0x29, 0xec}}
	iidIMFDXGIBuffer = wincom.GUID{Data1: 0xe7174cfa, Data2: 0x1c9e, Data3: 0x48b1, Data4: [8]byte{0x88, 0x66, 0x62, 0x62, 0x26, 0xbf, 0xc2, 0x58}}
)
