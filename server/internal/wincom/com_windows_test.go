//go:build windows

package wincom

import (
	"runtime"
	"testing"
	"unsafe"
)

func TestCOMLayoutsAndHRESULT(t *testing.T) {
	if unsafe.Sizeof(GUID{}) != 16 || unsafe.Sizeof(Object{}) != unsafe.Sizeof(uintptr(0)) {
		t.Fatal("bad COM object layout")
	}
	if CheckHR("ok", 0) != nil || CheckHR("already initialized", 1) != nil || CheckHR("failed", 0x80004005) == nil {
		t.Fatal("HRESULT sign bit was ignored")
	}
	var empty *Object
	empty.Release()
}

func TestCOMBalancedInitialization(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for range 2 {
		if err := Initialize(); err != nil {
			t.Fatal(err)
		}
		defer Uninitialize.Call()
	}
}
