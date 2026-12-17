package hostagent

import (
	"testing"
	"unsafe"
)

// Match the x64 SDK definitions used by the syscall bridge.
func TestNativeGPUABI(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64-bit GPU path only")
	}
	if unsafe.Sizeof(adapterDesc{}) != 304 || unsafe.Offsetof(adapterDesc{}.LUID) != 296 ||
		unsafe.Sizeof(outputDesc{}) != 96 || unsafe.Sizeof(dxgiOutduplFrameInfo{}) != 48 ||
		unsafe.Sizeof(processorStream{}) != 72 || unsafe.Offsetof(processorStream{}.Input) != 32 ||
		unsafe.Sizeof(mftOutputDataBuffer{}) != 32 || unsafe.Sizeof(d3d11Texture2DDesc{}) != 44 {
		t.Fatal("D3D11 or Media Foundation ABI mismatch")
	}
}
