package audio

import (
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/wincom"
)

var (
	RenderEnumeratorClass = windows.GUID{Data1: 0xbcde0395, Data2: 0xe52f, Data3: 0x467c, Data4: [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	RenderEnumeratorIID   = windows.GUID{Data1: 0xa95664d2, Data2: 0x9614, Data3: 0x4f35, Data4: [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
)

func DefaultRender(devices *wincom.Object) (*wincom.Object, string, error) {
	// eRender, eConsole
	dev, err := devices.GetObject("GetDefaultAudioEndpoint", 4, 0, 0)
	if err != nil {
		return nil, "", err
	}
	var id *uint16
	if err = dev.Invoke("IMMDevice.GetId", 5, unsafe.Pointer(&id)); err != nil {
		dev.Release()
		return nil, "", err
	}
	defer wincom.TaskMemFree.Call(uintptr(unsafe.Pointer(id)))
	return dev, windows.UTF16PtrToString(id), nil
}
