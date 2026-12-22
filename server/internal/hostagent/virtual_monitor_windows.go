package hostagent

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	locateDevice  = cfgMgr.NewProc("CM_Locate_DevNodeW")
	deviceChild   = cfgMgr.NewProc("CM_Get_Child")
	deviceSibling = cfgMgr.NewProc("CM_Get_Sibling")
	deviceID      = cfgMgr.NewProc("CM_Get_Device_IDW")
	monitorClass  = windows.GUID{Data1: 0xe6f07b5f, Data2: 0xee97, Data3: 0x4a90, Data4: [8]byte{0xb0, 0x76, 0x33, 0xf5, 0x7b, 0xf4, 0xea, 0xa7}}
)

type monitorSet map[string]bool

// Only accept monitor interfaces belonging to children of the exact software
// device. Driver names and DISPLAY numbers may be shared or recycled.
func vddMonitors(instanceID string) (monitorSet, string) {
	var node, child windows.DEVINST
	instance := windows.StringToUTF16Ptr(instanceID)
	if r, _, _ := locateDevice.Call(uintptr(unsafe.Pointer(&node)), uintptr(unsafe.Pointer(instance)), 0); r != 0 {
		return nil, fmt.Sprintf("locate=%d", r)
	}
	var status, problem uint32
	err := windows.CM_Get_DevNode_Status(&status, &problem, node, 0)
	detail := fmt.Sprintf("node=%#x problem=%d statusErr=%v", status, problem, err)
	monitors := monitorSet{}
	r, _, _ := deviceChild.Call(uintptr(unsafe.Pointer(&child)), uintptr(node), 0)
	for i := 0; r == 0 && i < 64; i++ {
		var id [256]uint16
		if code, _, _ := deviceID.Call(uintptr(child), uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)), 0); code == 0 {
			if paths, e := windows.CM_Get_Device_Interface_List(windows.UTF16ToString(id[:]), &monitorClass, 0); e == nil {
				for _, path := range paths {
					monitors[strings.ToLower(path)] = true
				}
			}
		}
		r, _, _ = deviceSibling.Call(uintptr(unsafe.Pointer(&child)), uintptr(child), 0)
	}
	return monitors, detail
}

// DISPLAYCONFIG_TARGET_DEVICE_NAME identifies the monitor independently of
// the GDI source that Windows chooses to drive it.
type ccdTargetDeviceName struct {
	Kind, Size            uint32
	Target                ccdEndpoint
	Flags, Technology     uint32
	Manufacturer, Product uint16
	Connector             uint32
	Friendly              [64]uint16
	Path                  [128]uint16
}

func queryTargetDeviceName(target ccdEndpoint) (ccdTargetDeviceName, bool) {
	info := ccdTargetDeviceName{Kind: 2, Target: target}
	info.Size = uint32(unsafe.Sizeof(info))
	status, _, _ := displayDeviceInfo.Call(uintptr(unsafe.Pointer(&info)))
	return info, status == 0
}

func targetMonitor(target ccdEndpoint) string {
	info, ok := queryTargetDeviceName(target)
	if !ok {
		return ""
	}
	return strings.ToLower(windows.UTF16ToString(info.Path[:]))
}

func (m monitorSet) attachedTo(name string) bool {
	if len(m) == 0 {
		return false
	}
	adapter := windows.StringToUTF16Ptr(name)
	for i := uintptr(0); ; i++ {
		var d displayDeviceW
		d.Size = uint32(unsafe.Sizeof(d))
		if r, _, _ := enumDisplayDevices.Call(uintptr(unsafe.Pointer(adapter)), i, uintptr(unsafe.Pointer(&d)), 1); r == 0 {
			return false
		}
		if d.Flags&1 != 0 && m[strings.ToLower(windows.UTF16ToString(d.ID[:]))] {
			return true
		}
	}
}
