//go:build windows

package hostagent

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	serviceElevationPrefix = `Local\XDesk.ServiceChange.`
	serviceElevationLimit  = 64 << 10
)

type serviceElevationRequest struct {
	EndpointKey string
	Uninstall   bool
	Args        []string
	Token       string
	Language    string
}

type serviceElevationResult struct{ Error string }

func writeServiceElevation(view []byte, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > len(view)-4 {
		return errors.New("Windows service request too large")
	}
	clear(view)
	binary.LittleEndian.PutUint32(view, uint32(len(data)))
	copy(view[4:], data)
	return nil
}

func readServiceElevation(view []byte, out any) error {
	length := int(binary.LittleEndian.Uint32(view))
	if length <= 0 || length > len(view)-4 {
		return errors.New("invalid Windows service request")
	}
	return json.Unmarshal(view[4:4+length], out)
}

func withServiceElevationView(mapping windows.Handle, run func([]byte) error) error {
	address, err := windows.MapViewOfFile(mapping, windows.FILE_MAP_WRITE, 0, 0, serviceElevationLimit)
	if err != nil {
		return err
	}
	defer windows.UnmapViewOfFile(address)
	return run(unsafe.Slice((*byte)(unsafe.Pointer(address)), serviceElevationLimit))
}

type serviceShellExecuteInfo struct {
	size, mask             uint32
	window                 windows.Handle
	verb, file, args, dir  *uint16
	show                   int32
	instance               windows.Handle
	idList                 uintptr
	class                  *uint16
	classKey               windows.Handle
	hotkey                 uint32
	iconOrMonitor, process windows.Handle
}

func launchElevatedServiceAction(exePath, name string) (windows.Handle, error) {
	file, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return 0, err
	}
	params, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{"-service-elevation-worker", name}))
	if err != nil {
		return 0, err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	var info serviceShellExecuteInfo
	info.size = uint32(unsafe.Sizeof(info))
	info.mask = 0x40 | 0x100 // SEE_MASK_NOCLOSEPROCESS | SEE_MASK_NOASYNC
	info.verb, info.file, info.args = verb, file, params
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := windows.NewLazySystemDLL("ole32.dll")
	if hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2); int32(hr) >= 0 {
		defer ole.NewProc("CoUninitialize").Call()
	}
	run := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	ok, _, launchErr := run.Call(uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(&info)
	if ok == 0 {
		return 0, launchErr
	}
	if info.process == 0 {
		return 0, errors.New("Windows did not return a service helper process")
	}
	return info.process, nil
}

func elevateServiceChange(exePath string, request serviceElevationRequest) error {
	request.Language = os.Getenv("XDESK_LANGUAGE")
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	// An administrator can approve with a different account. The mapping is
	// available only to the requesting user, administrators, and SYSTEM.
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	attrs := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	name := serviceElevationPrefix + rand.Text()
	ptr, _ := windows.UTF16PtrFromString(name)
	mapping, err := windows.CreateFileMapping(windows.InvalidHandle, &attrs, windows.PAGE_READWRITE, 0, serviceElevationLimit, ptr)
	if mapping != 0 {
		defer windows.CloseHandle(mapping)
	}
	if err != nil {
		return err
	}
	return withServiceElevationView(mapping, func(view []byte) error {
		if err := writeServiceElevation(view, request); err != nil {
			return err
		}
		child, err := launchElevatedServiceAction(exePath, name)
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return errors.New(hostText("已取消管理员授权", "Administrator approval was canceled"))
		}
		if err != nil {
			return err
		}
		defer windows.CloseHandle(child)
		status, err := windows.WaitForSingleObject(child, 90000)
		if err != nil {
			return err
		}
		if status == uint32(windows.WAIT_TIMEOUT) {
			return errors.New(hostText("等待系统服务操作超时", "Timed out waiting for the service operation"))
		}
		defer clear(view)
		var code uint32
		if err := windows.GetExitCodeProcess(child, &code); err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("Windows service helper exited with code %d", code)
		}
		var result serviceElevationResult
		if err := readServiceElevation(view, &result); err != nil {
			return err
		}
		if result.Error != "" {
			return errors.New(result.Error)
		}
		return nil
	})
}

func RunWindowsServiceElevationWorker(name string) error {
	suffix, ok := strings.CutPrefix(name, serviceElevationPrefix)
	if !ok || len(suffix) < 26 || len(suffix) > 64 || strings.IndexFunc(suffix, func(c rune) bool {
		return !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7')
	}) >= 0 || !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("invalid Windows service helper invocation")
	}
	open := windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenFileMappingW")
	ptr, _ := windows.UTF16PtrFromString(name)
	handle, _, err := open.Call(windows.FILE_MAP_WRITE, 0, uintptr(unsafe.Pointer(ptr)))
	runtime.KeepAlive(ptr)
	if handle == 0 {
		return err
	}
	mapping := windows.Handle(handle)
	defer windows.CloseHandle(mapping)
	return withServiceElevationView(mapping, func(view []byte) error {
		var request serviceElevationRequest
		if err := readServiceElevation(view, &request); err != nil {
			return err
		}
		if request.Language == "en" {
			_ = os.Setenv("XDESK_LANGUAGE", "en")
		} else {
			_ = os.Setenv("XDESK_LANGUAGE", "zh")
		}
		result := serviceElevationResult{}
		if err := applyElevatedServiceRequest(request); err != nil {
			result.Error = err.Error()
		}
		return writeServiceElevation(view, result)
	})
}

func applyElevatedServiceRequest(request serviceElevationRequest) error {
	if request.Uninstall {
		return UninstallWindowsService()
	}
	fields, err := serviceCommandFields(append([]string{"-service-run"}, request.Args...))
	if err != nil || fields["-token"] != 0 || fields["-service-credential"] != 0 || request.Token == "" {
		return errors.New("invalid Windows service installation request")
	}
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	return InstallWindowsService(exePath, request.Args, request.Token, request.EndpointKey)
}
