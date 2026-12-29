//go:build windows

package winservice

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

	"xdesk/server/internal/hostagent/hostlang"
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

// The mapping belongs to this process. Copy a bounded snapshot before
// decoding so JSON never aliases a view shared with the other helper.
type elevationView uintptr

func (view elevationView) store(data *[serviceElevationLimit]byte) error {
	var n uintptr
	if err := windows.WriteProcessMemory(windows.CurrentProcess(), uintptr(view), &data[0], serviceElevationLimit, &n); err != nil {
		return err
	}
	if n != serviceElevationLimit {
		return errors.New("short Windows service mapping write")
	}
	return nil
}

func (view elevationView) write(value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	defer clear(data)
	if len(data) > serviceElevationLimit-4 {
		return errors.New("Windows service request too large")
	}
	var snapshot [serviceElevationLimit]byte
	defer clear(snapshot[:])
	binary.LittleEndian.PutUint32(snapshot[:], uint32(len(data)))
	copy(snapshot[4:], data)
	return view.store(&snapshot)
}

func (view elevationView) read(out any) error {
	var snapshot [serviceElevationLimit]byte
	defer clear(snapshot[:])
	var n uintptr
	if err := windows.ReadProcessMemory(windows.CurrentProcess(), uintptr(view), &snapshot[0], serviceElevationLimit, &n); err != nil {
		return err
	}
	length := int(binary.LittleEndian.Uint32(snapshot[:]))
	if n != serviceElevationLimit || length <= 0 || length > serviceElevationLimit-4 {
		return errors.New("invalid Windows service request")
	}
	return json.Unmarshal(snapshot[4:4+length], out)
}

func withServiceElevationView(mapping windows.Handle, run func(elevationView) error) error {
	address, err := windows.MapViewOfFile(mapping, windows.FILE_MAP_WRITE, 0, 0, serviceElevationLimit)
	if err != nil {
		return err
	}
	defer windows.UnmapViewOfFile(address)
	return run(elevationView(address))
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
	return withServiceElevationView(mapping, func(view elevationView) error {
		if err := view.write(request); err != nil {
			return err
		}
		child, err := launchElevatedServiceAction(exePath, name)
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return errors.New(hostlang.Text("已取消管理员授权", "Administrator approval was canceled"))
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
			return errors.New(hostlang.Text("等待系统服务操作超时", "Timed out waiting for the service operation"))
		}
		defer view.store(&[serviceElevationLimit]byte{})
		var code uint32
		if err := windows.GetExitCodeProcess(child, &code); err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("Windows service helper exited with code %d", code)
		}
		var result serviceElevationResult
		if err := view.read(&result); err != nil {
			return err
		}
		if result.Error != "" {
			return errors.New(result.Error)
		}
		return nil
	})
}

func RunElevationWorker(name string) error {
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
	return withServiceElevationView(mapping, func(view elevationView) error {
		var request serviceElevationRequest
		if err := view.read(&request); err != nil {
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
		return view.write(result)
	})
}

func applyElevatedServiceRequest(request serviceElevationRequest) error {
	if request.Uninstall {
		return Uninstall()
	}
	fields, err := serviceCommandFields(append([]string{"-service-run"}, request.Args...))
	if err != nil || fields["-token"] != 0 || fields["-service-credential"] != 0 || request.Token == "" {
		return errors.New("invalid Windows service installation request")
	}
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	return Install(exePath, request.Args, request.Token, request.EndpointKey)
}
