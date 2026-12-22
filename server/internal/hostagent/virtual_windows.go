//go:build windows

package hostagent

import (
	"hash/crc32"
	"log"
	"runtime"
	"sort"
	"strconv"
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
	vddDevices   sync.Map // output ID -> *virtualDevice
	vddID        uint32   // automatic display

	onCreated = syscall.NewCallback(func(handle, hr, context uintptr, id *uint16) uintptr {
		if int32(hr) >= 0 && id != nil {
			instance := windows.UTF16PtrToString(id)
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
type virtualDevice struct {
	modeMu      sync.Mutex
	modeSource  [32]uint16
	modes       []DisplayMode
	modeExpires time.Time
	instance    string
	slot        int
	automatic   bool
	handle      uintptr
}

const baseVDDInstance = "XDeskVirtualDisplay"

type adapterInfo struct {
	name                              string
	virtual, owned, attached, primary bool
	ownedID                           uint32
}

// EnumDisplayDevices may expose a Control\Video key rather than a Class key.
// Match the video GUID registered for this device, never just the driver model.
func ownedAdapterKey(key, instance string) bool {
	path := `SYSTEM\CurrentControlSet\Enum\` + instance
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
func adapterInstanceFromName(name [32]uint16) string {
	if openGDIAdapter.Find() != nil || closeGDIAdapter.Find() != nil || displayDeviceInfo.Find() != nil {
		return ""
	}
	var source struct {
		Name     [32]uint16
		Handle   uint32
		LUID     [2]uint32
		SourceID uint32
	}
	source.Name = name
	if status, _, _ := openGDIAdapter.Call(uintptr(unsafe.Pointer(&source))); int32(status) < 0 {
		return ""
	}
	defer closeGDIAdapter.Call(uintptr(unsafe.Pointer(&source.Handle)))
	return adapterInstanceFromLUID(source.LUID)
}

func adapterInstanceFromLUID(luid [2]uint32) string {
	var info struct {
		Kind, Size uint32
		LUID       [2]uint32
		ID         uint32
		Path       [128]uint16
	}
	info.Kind, info.Size, info.LUID = 4, uint32(unsafe.Sizeof(info)), luid
	if status, _, _ := displayDeviceInfo.Call(uintptr(unsafe.Pointer(&info))); status != 0 {
		return ""
	}
	path := strings.TrimPrefix(syscall.UTF16ToString(info.Path[:]), `\\?\`)
	instance, _, ok := strings.Cut(path, "#{")
	if !ok {
		return ""
	}
	return strings.ReplaceAll(instance, "#", `\`)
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
	monitors := map[uint32]monitorSet{}
	instances := map[uint32]string{}
	vddDevices.Range(func(k, v any) bool {
		id, dev := k.(uint32), v.(*virtualDevice)
		instances[id] = dev.instance
		monitors[id], _ = vddMonitors(dev.instance)
		return true
	})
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
		virtual := false
		for _, tag := range []string{"virtual display", "mttvdd", "sudovda", "iddsample", "parsec virtual", "rustdesk"} {
			if strings.Contains(desc, tag) {
				virtual = true
				break
			}
		}
		var ownedID uint32
		if len(instances) > 0 {
			deviceID, key := syscall.UTF16ToString(d.ID[:]), syscall.UTF16ToString(d.Key[:])
			adapterInstance := adapterInstanceFromName(d.Name)
			for candidate, instance := range instances {
				if strings.EqualFold(deviceID, instance) || strings.EqualFold(adapterInstance, instance) ||
					ownedAdapterKey(key, instance) || (d.Flags&1 != 0 && d.Flags&4 == 0 && monitors[candidate].attachedTo(name)) {
					if ownedID != 0 {
						ownedID = 0
						break
					}
					ownedID = candidate
				}
			}
		}
		out[id] = adapterInfo{name, virtual || ownedID != 0, ownedID != 0, d.Flags&1 != 0, d.Flags&4 != 0, ownedID}

	}
}

func requestVirtualMode(name string, w, h, hz int) bool {
	device := windows.StringToUTF16Ptr(name)
	dm := devModeW{DmFields: 0x80000 | 0x100000 | 0x400000, DmPelsWidth: uint32(w), DmPelsHeight: uint32(h), DmDisplayFrequency: uint32(hz)}
	dm.DmSize = uint16(unsafe.Sizeof(dm))
	// Preserve the position assigned by Windows.
	for _, flags := range []uintptr{2, 0} {
		r, _, _ := changeMode.Call(uintptr(unsafe.Pointer(device)), uintptr(unsafe.Pointer(&dm)), 0, flags, 0)
		if int32(r) != 0 {
			log.Printf("[display] mode %s %dx%d@%d flags=%#x status=%d", name, w, h, hz, flags, int32(r))
			return false
		}
	}
	return true
}

func applyVirtualMode(name string, w, h, hz int) {
	if requestVirtualMode(name, w, h, hz) || (hz != 60 && requestVirtualMode(name, w, h, 60)) {
		return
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
	return newWindowsDisplay(w, h, hz, true)
}

func closeExtension(id uint32) {
	vddMu.Lock()
	defer vddMu.Unlock()
	closeWindowsDisplay(id)
}

func closeWindowsDisplay(id uint32) {
	if value, ok := vddDevices.LoadAndDelete(id); ok {
		closeDevice.Call(value.(*virtualDevice).handle)
	}
}

func SetVirtualDisplay(enabled bool, w, h, hz int) uint32 {
	vddMu.Lock()
	if !enabled {
		closeWindowsDisplay(vddID)
		vddID = 0
		vddMu.Unlock()
		return 0
	}
	id := vddID
	vddMu.Unlock()
	if id != 0 {
		return id
	}
	id, _ = newWindowsDisplay(w, h, hz, false)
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
func newWindowsDisplay(w, h, hz int, extend bool) (uint32, string) {
	vddMu.Lock()
	defer vddMu.Unlock()
	if !extend && vddID != 0 {
		return vddID, ""
	}
	if createDevice.Find() != nil || closeDevice.Find() != nil || !windows.GetCurrentProcessToken().IsElevated() {
		return 0, "extend_driver"
	}
	var id uint32
	var name, instance string
	slot := 1
	for ; slot <= 4; slot++ {
		name = baseVDDInstance
		if slot > 1 {
			name += strconv.Itoa(slot)
		}
		instance = `SWD\XDesk\` + name
		id = crc32.ChecksumIEEE([]byte(instance))
		if _, exists := vddDevices.Load(id); !exists {
			break
		}
		id = 0
	}
	if id == 0 {
		return 0, "extend_limit"
	}
	log.Printf("[display] creating virtual display extend=%v requested=%dx%d@%d instance=%s", extend, w, h, hz, instance)
	hardware := append(windows.StringToUTF16("MttVDD"), 0)
	info := softwareDevice{instance: windows.StringToUTF16Ptr(name), hardware: &hardware[0], flags: 1 | 2 | 8, description: windows.StringToUTF16Ptr("XDesk Virtual Display")}
	info.size = uint32(unsafe.Sizeof(info))
	var handle uintptr
	hr, _, _ := createDevice.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("XDesk"))), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(`HTREE\ROOT\0`))), uintptr(unsafe.Pointer(&info)), 0, 0, onCreated, 0, uintptr(unsafe.Pointer(&handle)))
	runtime.KeepAlive(info)
	if int32(hr) < 0 || handle == 0 {
		log.Printf("[display] SwDeviceCreate: %#x", uint32(hr))
		return 0, "extend_driver"
	}
	dev := &virtualDevice{instance: instance, handle: handle, slot: slot, automatic: !extend}
	vddDevices.Store(id, dev)
	var activation vddActivation
	var triedExtend bool
	// Global projection is safe to offer only for the first XDesk screen.
	live := 0
	vddDevices.Range(func(_, _ any) bool { live++; return live < 2 })
	if live > 1 && !(live == 2 && vddID != 0) {
		triedExtend = true
	}
	failure := "extend_driver"
	start := time.Now()
	var previous, configured string
	for i := 0; time.Since(start) < 10*time.Second; i++ {
		time.Sleep(100 * time.Millisecond)
		var selected adapterInfo
		adapters := enumerateAdapters(extend)
		var activeCount, detachedCount int
		for _, d := range adapters {
			if d.ownedID != id {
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
					if applied, handled := enableVDDPath(selected.name, instance, &triedExtend); handled {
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
		if !extend {
			vddID = id
		}
		log.Printf("[display] matched %s as XDesk output %d", selected.name, id)
		return id, ""
	}
	log.Printf("[display] no independent XDesk output after %s, closing software device", time.Since(start).Round(time.Millisecond))
	closeWindowsDisplay(id)
	if extend {
		waitForWindowsLayout()
	}
	return 0, failure
}

func supportedWindowsModes(id uint32, name [32]uint16) []DisplayMode {
	v, ok := vddDevices.Load(id)
	if !ok {
		return nil
	}
	device := v.(*virtualDevice)
	device.modeMu.Lock()
	defer device.modeMu.Unlock()
	if device.modeSource == name && time.Now().Before(device.modeExpires) {
		return device.modes
	}
	device.modes = enumWindowsModes(name)
	device.modeSource = name
	device.modeExpires = time.Now().Add(2 * time.Second)
	return device.modes
}

func enumWindowsModes(name [32]uint16) []DisplayMode {
	seen := map[DisplayMode]bool{}
	var modes []DisplayMode
	// Enumerate to exhaustion. Index zero refreshes the driver mode table.
	for i := uintptr(0); ; i++ {
		var dm devModeW
		dm.DmSize = uint16(unsafe.Sizeof(dm))
		r, _, _ := procEnumDisplaySettings.Call(uintptr(unsafe.Pointer(&name[0])), i, uintptr(unsafe.Pointer(&dm)))
		if r == 0 {
			break
		}
		mode := DisplayMode{Width: int(dm.DmPelsWidth), Height: int(dm.DmPelsHeight), RefreshRate: int(dm.DmDisplayFrequency)}
		if !supportedExtensionMode(mode.Width, mode.Height, mode.RefreshRate) || seen[mode] {
			continue
		}
		seen[mode] = true
		modes = append(modes, mode)
	}
	sort.Slice(modes, func(i, j int) bool {
		left, right := modes[i], modes[j]
		if left.Width != right.Width {
			return left.Width < right.Width
		}
		if left.Height != right.Height {
			return left.Height < right.Height
		}
		return left.RefreshRate < right.RefreshRate
	})
	return modes
}
