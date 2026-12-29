package privacy

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"

	audioenc "xdesk/server/internal/hostagent/audio"
	"xdesk/server/internal/wincom"
)

// IAudioEndpointVolume. Reopen the original endpoint by ID on disconnect.
func endpointMute(id string, mute bool) (string, bool, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := wincom.InitializeEx.Call(0, 0)
	if err := wincom.CheckHR("CoInitializeEx", hr); err != nil {
		return "", false, err
	}
	defer wincom.Uninitialize.Call()
	var devices *wincom.Object
	hr, _, _ = wincom.CreateInstance.Call(uintptr(unsafe.Pointer(&audioenc.RenderEnumeratorClass)), 0, 1, uintptr(unsafe.Pointer(&audioenc.RenderEnumeratorIID)), uintptr(unsafe.Pointer(&devices)))
	if err := wincom.CheckHR("MMDeviceEnumerator", hr); err != nil {
		return "", false, err
	}
	defer devices.Release()
	var dev *wincom.Object
	var err error
	if id == "" {
		dev, id, err = audioenc.DefaultRender(devices)
	} else {
		ptr, e := windows.UTF16PtrFromString(id)
		if e != nil {
			return "", false, e
		}
		dev, err = devices.GetObject("GetDevice", 5, unsafe.Pointer(ptr))
	}
	if err != nil {
		return "", false, err
	}
	defer dev.Release()
	iid := windows.GUID{Data1: 0x5cdf2c82, Data2: 0x841e, Data3: 0x4546, Data4: [8]byte{0x97, 0x22, 0x0c, 0xf7, 0x40, 0x78, 0x22, 0x9a}}
	vol, err := dev.GetObject("IAudioEndpointVolume", 3, unsafe.Pointer(&iid), 23, 0)
	if err != nil {
		return "", false, err
	}
	defer vol.Release()
	var state int32
	if err = vol.Invoke("GetMute", 15, unsafe.Pointer(&state)); err != nil {
		return "", false, err
	}
	if (state != 0) == mute {
		return id, false, nil
	}
	flag := 0
	if mute {
		if err := recordPrivacyUndo(privacyUndo{Kind: "windows-audio", Target: id}); err != nil {
			return id, false, err
		}
		flag = 1
	}
	err = vol.Invoke("SetMute", 14, flag, 0)
	if mute && err != nil {
		var actualState int32
		if readErr := vol.Invoke("GetMute", 15, unsafe.Pointer(&actualState)); readErr == nil && actualState == 0 {
			clearPrivacyUndo(privacyUndo{Kind: "windows-audio", Target: id})
		}
	}
	return id, err == nil, err
}
func MuteOutput() (RestoreMute, error) {
	id, changed, err := endpointMute("", true)
	if !changed {
		return nil, err
	}
	return func() error {
		if err := restoreWindowsPrivacyAudio(id); err != nil {
			return err
		}
		clearPrivacyUndo(privacyUndo{Kind: "windows-audio", Target: id})
		return nil
	}, nil
}
