//go:build windows

package hostagent

import (
	"hash/crc32"
	"log"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func displayEvents() func() { return func() {} }
func displayEpoch() uint64  { return 0 }

var (
	cfgMgr       = windows.NewLazySystemDLL("cfgmgr32.dll")
	createDevice = cfgMgr.NewProc("SwDeviceCreate")
	closeDevice  = cfgMgr.NewProc("SwDeviceClose")
	changeMode   = user32.NewProc("ChangeDisplaySettingsExW")
	vddMu        sync.Mutex
	vddHandle    uintptr
	vddID        uint32
	onCreated    = syscall.NewCallback(func(handle, hr, context, id uintptr) uintptr {
		if int32(hr) < 0 {
			log.Printf("[display] software device creation failed: %#x", uint32(hr))
		}
		return 0
	})
)

// SW_DEVICE_CREATE_INFO, including the native pointer alignment on ARM64.
type softwareDevice struct {
	size                           uint32
	instance, hardware, compatible *uint16
	container                      *windows.GUID
	flags                          uint32
	description, location          *uint16
	security                       uintptr
}

// DISPLAYn can be reused by a physical screen during PnP reconfiguration.
// Keep the software instance in a separate ID for its entire lifetime.
var softwareOutputID = crc32.ChecksumIEEE([]byte(`SWD\XDesk\XDeskVirtualDisplay`))

type adapterInfo struct {
	name           string
	virtual, owned bool
}

// Some adapters expose only the hardware ID via EnumDisplayDevices.
// Match the PnP instance's driver key rather than a shared model name.
func ownedAdapterKey(key string) bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Enum\SWD\XDesk\XDeskVirtualDisplay`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	driver, _, err := k.GetStringValue("Driver")
	return err == nil && driver != "" && strings.HasSuffix(strings.ToLower(key), strings.ToLower(`\Control\Class\`+driver))
}
func windowsAdapters() map[uint32]adapterInfo {
	out := make(map[uint32]adapterInfo)
	enum := user32.NewProc("EnumDisplayDevicesW")
	for i := uintptr(0); ; i++ {
		var d struct {
			Size        uint32
			Name        [32]uint16
			Description [128]uint16
			Flags       uint32
			ID, Key     [128]uint16
		}
		d.Size = uint32(unsafe.Sizeof(d))
		if ok, _, _ := enum.Call(0, i, uintptr(unsafe.Pointer(&d)), 0); ok == 0 {
			return out
		}
		if d.Flags&1 == 0 {
			continue
		}
		name := syscall.UTF16ToString(d.Name[:])
		id := crc32.ChecksumIEEE([]byte(name))
		if id == 0 {
			id = 1
		}
		desc := strings.ToLower(syscall.UTF16ToString(d.Description[:]))
		owned := strings.EqualFold(syscall.UTF16ToString(d.ID[:]), `SWD\XDesk\XDeskVirtualDisplay`)
		virtual := owned
		for _, tag := range []string{"virtual display", "mttvdd", "sudovda", "iddsample", "parsec virtual", "rustdesk"} {
			if strings.Contains(desc, tag) {
				virtual = true
				break
			}
		}
		if virtual && !owned {
			owned = ownedAdapterKey(syscall.UTF16ToString(d.Key[:]))
		}
		out[id] = adapterInfo{name, virtual, owned}
	}
}

func applyVirtualMode(name string, w, h, hz int) {
	device := windows.StringToUTF16Ptr(name)
	for _, rate := range []int{hz, 60} {
		dm := devModeW{DmFields: 0x80000 | 0x100000 | 0x400000, DmPelsWidth: uint32(w), DmPelsHeight: uint32(h), DmDisplayFrequency: uint32(rate)}
		dm.DmSize = uint16(unsafe.Sizeof(dm))
		set := func(flags uintptr) bool {
			r, _, _ := changeMode.Call(uintptr(unsafe.Pointer(device)), uintptr(unsafe.Pointer(&dm)), 0, flags, 0)
			return int32(r) == 0
		}
		if set(2) && set(0) {
			return
		}
		if rate == 60 {
			break
		}
	}
	log.Printf("[display] requested %dx%d @ %d Hz unavailable, keeping driver mode", w, h, hz)
}

// Keep the default SwDeviceLifetimeHandle. Windows removes this node even
// when a service worker is terminated without running its Go defers.
func SetVirtualDisplay(enabled bool, w, h, hz int) uint32 {
	vddMu.Lock()
	defer vddMu.Unlock()
	if !enabled {
		if vddHandle != 0 {
			closeDevice.Call(vddHandle)
			vddHandle = 0
			vddID = 0
		}
		return 0
	}
	if vddHandle != 0 {
		return vddID
	}
	if createDevice.Find() != nil || closeDevice.Find() != nil || !windows.GetCurrentProcessToken().IsElevated() {
		return 0
	}
	hardware := append(windows.StringToUTF16("MttVDD"), 0)
	info := softwareDevice{instance: windows.StringToUTF16Ptr("XDeskVirtualDisplay"), hardware: &hardware[0], flags: 1 | 2 | 8, description: windows.StringToUTF16Ptr("XDesk Virtual Display")}
	info.size = uint32(unsafe.Sizeof(info))
	var handle uintptr
	hr, _, _ := createDevice.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("XDesk"))), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(`HTREE\ROOT\0`))), uintptr(unsafe.Pointer(&info)), 0, 0, onCreated, 0, uintptr(unsafe.Pointer(&handle)))
	runtime.KeepAlive(info)
	if int32(hr) < 0 || handle == 0 {
		log.Printf("[display] SwDeviceCreate: %#x", uint32(hr))
		return 0
	}
	for i := 0; i < 50; i++ {
		time.Sleep(100 * time.Millisecond)
		var name string
		for _, d := range windowsAdapters() {
			if !d.owned {
				continue
			}
			if name != "" {
				log.Print("[display] VDD returned multiple outputs for one device, closing it")
				closeDevice.Call(handle)
				return 0
			}
			name = d.name
		}
		if name != "" {
			applyVirtualMode(name, w, h, hz)
			vddHandle, vddID = handle, softwareOutputID
			return vddID
		}
	}
	closeDevice.Call(handle)
	return 0
}
