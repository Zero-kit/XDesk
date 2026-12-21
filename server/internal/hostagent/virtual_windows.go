//go:build windows

package hostagent

import (
	"hash/crc32"
	"log"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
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
	instancePath atomic.Pointer[string]

	onCreated = syscall.NewCallback(func(handle, hr, context uintptr, id *uint16) uintptr {
		if int32(hr) >= 0 && id != nil {
			instance := windows.UTF16PtrToString(id)
			instancePath.Store(&instance)
			log.Printf("[display] created software device %s", instance)
		}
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
	name                              string
	virtual, owned, attached, primary bool
}

func vddInstance() string {
	if instance := instancePath.Load(); instance != nil && *instance != "" {
		return *instance
	}
	return `SWD\XDesk\XDeskVirtualDisplay`
}

// EnumDisplayDevices may expose a Control\Video key rather than a Class key.
// Match the video GUID registered for this device, never just the driver model.
func ownedAdapterKey(key string) bool {
	path := `SYSTEM\CurrentControlSet\Enum\` + vddInstance()
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	driver, _, _ := k.GetStringValue("Driver")
	if driver != "" && strings.HasSuffix(strings.ToLower(key), strings.ToLower(`\Control\Class\`+driver)) {
		return true
	}
	params, err := registry.OpenKey(k, `Device Parameters`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer params.Close()
	videoID, _, _ := params.GetStringValue("VideoID")
	return videoID != "" && strings.Contains(strings.ToLower(key), strings.ToLower(`\Control\Video\`+videoID+`\`))
}

var (
	gdiDisplay        = windows.NewLazySystemDLL("gdi32.dll")
	openGDIAdapter    = gdiDisplay.NewProc("D3DKMTOpenAdapterFromGdiDisplayName")
	closeGDIAdapter   = gdiDisplay.NewProc("D3DKMTCloseAdapter")
	displayDeviceInfo = user32.NewProc("DisplayConfigGetDeviceInfo")
)

// Resolve the GDI source through its adapter LUID when the PnP key is opaque.
func ownedAdapterPath(name [32]uint16) bool {
	if openGDIAdapter.Find() != nil || closeGDIAdapter.Find() != nil || displayDeviceInfo.Find() != nil {
		return false
	}
	var source struct {
		Name     [32]uint16
		Handle   uint32
		LUID     [2]uint32
		SourceID uint32
	}
	source.Name = name
	if status, _, _ := openGDIAdapter.Call(uintptr(unsafe.Pointer(&source))); int32(status) < 0 {
		return false
	}
	defer closeGDIAdapter.Call(uintptr(unsafe.Pointer(&source.Handle)))
	return ownedAdapterLUID(source.LUID)
}

func ownedAdapterLUID(luid [2]uint32) bool {
	var info struct {
		Kind, Size uint32
		LUID       [2]uint32
		ID         uint32
		Path       [128]uint16
	}
	info.Kind, info.Size, info.LUID = 4, uint32(unsafe.Sizeof(info)), luid
	if status, _, _ := displayDeviceInfo.Call(uintptr(unsafe.Pointer(&info))); status != 0 {
		return false
	}
	path := strings.TrimPrefix(syscall.UTF16ToString(info.Path[:]), `\\?\`)
	instance, _, ok := strings.Cut(path, "#{")
	return ok && strings.EqualFold(strings.ReplaceAll(instance, "#", `\`), vddInstance())
}

var enumDisplayDevices = user32.NewProc("EnumDisplayDevicesW")

type displayDeviceW struct {
	Size        uint32
	Name        [32]uint16
	Description [128]uint16
	Flags       uint32
	ID, Key     [128]uint16
}

func windowsAdapters() map[uint32]adapterInfo { return enumerateAdapters(false) }
func enumerateAdapters(includeInactive bool) map[uint32]adapterInfo {
	out := make(map[uint32]adapterInfo)
	var monitors monitorSet
	if instancePath.Load() != nil {
		monitors, _ = vddMonitors()
	}
	for i := uintptr(0); ; i++ {
		var d displayDeviceW
		d.Size = uint32(unsafe.Sizeof(d))
		if ok, _, _ := enumDisplayDevices.Call(0, i, uintptr(unsafe.Pointer(&d)), 0); ok == 0 {
			return out
		}
		if !includeInactive && d.Flags&1 == 0 {
			continue
		}
		name := syscall.UTF16ToString(d.Name[:])
		id := crc32.ChecksumIEEE([]byte(name))
		if id == 0 {
			id = 1
		}
		desc := strings.ToLower(syscall.UTF16ToString(d.Description[:]))
		owned := strings.EqualFold(syscall.UTF16ToString(d.ID[:]), vddInstance())
		virtual := owned
		for _, tag := range []string{"virtual display", "mttvdd", "sudovda", "iddsample", "parsec virtual", "rustdesk"} {
			if strings.Contains(desc, tag) {
				virtual = true
				break
			}
		}
		if !owned && (virtual || instancePath.Load() != nil) {
			owned = ownedAdapterKey(syscall.UTF16ToString(d.Key[:])) || ownedAdapterPath(d.Name)
			virtual = virtual || owned
		}
		if !owned && d.Flags&1 != 0 && d.Flags&4 == 0 && monitors.attachedTo(name) {
			owned, virtual = true, true
		}
		out[id] = adapterInfo{name, virtual, owned, d.Flags&1 != 0, d.Flags&4 != 0}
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

// Desktop Duplication loses access during PnP changes. Do not reopen it on
// the transient clone or fallback resolution seen while Windows reconfigures.
func waitForWindowsLayout() {
	var state topology
	for i := 0; i < 30; i++ {
		time.Sleep(100 * time.Millisecond)
		ds, ok := displaySnapshot()
		if state.stable(time.Now(), 0, ds, ok && len(ds) > 0) {
			return
		}
	}
}

func createExtension(w, h, hz int) (uint32, string) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return 0, "extend_permission"
	}

	id, failure := setWindowsDisplay(true, w, h, hz, true)
	if id == 0 {
		instancePath.Store(nil)
		waitForWindowsLayout()
	}
	return id, failure
}

func SetVirtualDisplay(enabled bool, w, h, hz int) uint32 {
	id, _ := setWindowsDisplay(enabled, w, h, hz, false)
	return id
}

// Only move an identified XDesk output. Do not change the global projection
// mode, persist layout changes or reposition physical displays.
func attachExtension(name string, w, h, hz int) bool {
	x, _, _ := procGetSystemMetrics.Call(76)
	width, _, _ := procGetSystemMetrics.Call(78)
	if int32(width) <= 0 {
		return false
	}
	device := windows.StringToUTF16Ptr(name)
	for _, size := range [][3]int{{w, h, hz}, {1920, 1080, 0}, {1280, 720, 0}} {
		dm := devModeW{DmFields: 0x20 | 0x80000 | 0x100000 | 0x400000, DmPositionX: int32(x) + int32(width), DmPelsWidth: uint32(size[0]), DmPelsHeight: uint32(size[1]), DmDisplayFrequency: uint32(size[2])}
		if size[2] == 0 {
			dm.DmFields &^= 0x400000 // let the driver select a supported refresh rate
		}
		dm.DmSize = uint16(unsafe.Sizeof(dm))
		set := func(flags uintptr) bool {
			r, _, _ := changeMode.Call(uintptr(unsafe.Pointer(device)), uintptr(unsafe.Pointer(&dm)), 0, flags, 0)
			if int32(r) != 0 {
				log.Printf("[display] ChangeDisplaySettingsEx %s %dx%d@%d flags=%#x status=%d", name, size[0], size[1], size[2], flags, int32(r))
			}
			return int32(r) == 0
		}
		if set(2) && set(0) {
			log.Printf("[display] enabled %s at x=%d %dx%d@%d", name, dm.DmPositionX, size[0], size[1], size[2])
			return true
		}
	}
	return false
}

// Keep the default SwDeviceLifetimeHandle. Windows removes this node even
// when a service worker is terminated without running its Go defers.
func setWindowsDisplay(enabled bool, w, h, hz int, extend bool) (uint32, string) {
	vddMu.Lock()
	defer vddMu.Unlock()
	if !enabled {
		if vddHandle != 0 {
			closeDevice.Call(vddHandle)
			vddHandle = 0
			vddID = 0
			instancePath.Store(nil)
			if displayTransition.Load() {
				waitForWindowsLayout()
			}
		}
		return 0, ""
	}
	if vddHandle != 0 {
		return vddID, ""
	}
	if createDevice.Find() != nil || closeDevice.Find() != nil || !windows.GetCurrentProcessToken().IsElevated() {
		return 0, "extend_driver"
	}
	instancePath.Store(nil)
	log.Printf("[display] creating virtual display extend=%v requested=%dx%d@%d", extend, w, h, hz)
	hardware := append(windows.StringToUTF16("MttVDD"), 0)
	info := softwareDevice{instance: windows.StringToUTF16Ptr("XDeskVirtualDisplay"), hardware: &hardware[0], flags: 1 | 2 | 8, description: windows.StringToUTF16Ptr("XDesk Virtual Display")}
	info.size = uint32(unsafe.Sizeof(info))
	var handle uintptr
	hr, _, _ := createDevice.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("XDesk"))), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(`HTREE\ROOT\0`))), uintptr(unsafe.Pointer(&info)), 0, 0, onCreated, 0, uintptr(unsafe.Pointer(&handle)))
	runtime.KeepAlive(info)
	if int32(hr) < 0 || handle == 0 {
		log.Printf("[display] SwDeviceCreate: %#x", uint32(hr))
		return 0, "extend_driver"
	}
	var activation vddActivation
	failure := "extend_driver"
	start := time.Now()
	var previous, configured string
	for i := 0; time.Since(start) < 10*time.Second; i++ {
		time.Sleep(100 * time.Millisecond)
		var selected adapterInfo
		adapters := enumerateAdapters(extend)
		var activeCount, detachedCount int
		for _, d := range adapters {
			if !d.owned {
				continue
			}
			if d.attached {
				activeCount++
			} else {
				detachedCount++
			}
			if !selected.attached {
				selected = d
			}
		}
		// A detached source can linger when the monitor moves to another
		// active source. Never pick between two equally eligible outputs.
		if activeCount > 1 || (activeCount == 0 && detachedCount > 1) {
			if i == 9 || i == 49 || i == 99 {
				log.Printf("[display] ambiguous VDD sources: active=%d detached=%d", activeCount, detachedCount)
			}
			previous = ""
			continue
		}
		if i == 9 || i == 49 {
			log.Printf("[display] waiting for VDD: owned=%+v adapters=%d", selected, len(adapters))
		}
		if selected.name == "" || (extend && time.Since(start) < time.Second) {
			previous = ""
			continue
		}
		if extend {
			failure = "extend_attach"
			if selected.primary {
				previous = ""
				continue
			}
			var mode devModeW
			mode.DmSize = uint16(unsafe.Sizeof(mode))
			device := windows.StringToUTF16Ptr(selected.name)
			if selected.attached {
				ok, _, _ := procEnumDisplaySettings.Call(uintptr(unsafe.Pointer(device)), ^uintptr(0), uintptr(unsafe.Pointer(&mode)))
				if ok == 0 {
					previous = ""
					continue
				}
			}
			if !selected.attached || (mode.DmPositionX == 0 && mode.DmPositionY == 0) {
				previous = ""
				activation.try(time.Now(), func() bool {
					if applied, handled := enableVDDPath(selected.name); handled {
						return applied
					}
					if attachExtension(selected.name, w, h, hz) {
						configured = selected.name
						return true
					}
					return false
				})
				continue
			}
		}
		if !selected.attached || previous != selected.name {
			previous = selected.name
			continue
		}
		if configured != selected.name {
			applyVirtualMode(selected.name, w, h, hz)
		}
		vddHandle, vddID = handle, softwareOutputID
		log.Printf("[display] matched %s as XDesk output %d", selected.name, vddID)
		return vddID, ""
	}
	log.Printf("[display] no independent XDesk output after %s, closing software device", time.Since(start).Round(time.Millisecond))
	closeDevice.Call(handle)
	return 0, failure
}
