//go:build windows

package hostagent

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const WindowsServiceName = "XDeskHostService"

var (
	serviceWorkerMode atomic.Bool

	advapi32Svc                = windows.NewLazySystemDLL("advapi32.dll")
	kernel32Svc                = windows.NewLazySystemDLL("kernel32.dll")
	sasDLL                     = windows.NewLazySystemDLL("sas.dll")
	procWTSGetActiveConsole     = kernel32Svc.NewProc("WTSGetActiveConsoleSessionId")
	procOpenInputDesktop        = user32.NewProc("OpenInputDesktop")
	procSetThreadDesktop        = user32.NewProc("SetThreadDesktop")
	procCloseDesktop            = user32.NewProc("CloseDesktop")
	procGetUserObjectInfoW      = user32.NewProc("GetUserObjectInformationW")
	procSendSAS                 = sasDLL.NewProc("SendSAS")
	procCreateProcessAsUserW    = advapi32Svc.NewProc("CreateProcessAsUserW")
	lastLoggedDesktop           atomic.Value
)

// InitServiceLog routes service/worker logs to %ProgramData%\XDesk\service.log so UAC/desktop transitions are observable.
func InitServiceLog() {
	dir := filepath.Join(os.Getenv("ProgramData"), "XDesk")
	if dir == "XDesk" {
		dir = filepath.Join(os.TempDir(), "XDesk")
	}
	_ = os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(filepath.Join(dir, "service.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		log.SetOutput(f)
	}
}

// EnableServiceInputDesktop enables automatic switching to the active input desktop
// (including Winlogon / UAC Secure Desktop) when running as a SYSTEM service worker.
func EnableServiceInputDesktop(on bool) {
	serviceWorkerMode.Store(on)
}

func desktopNameOf(hDesk uintptr) string {
	var buf [128]uint16
	var need uint32
	const uoiName = 2
	if r, _, _ := procGetUserObjectInfoW.Call(hDesk, uoiName, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&need))); r != 0 {
		return syscall.UTF16ToString(buf[:])
	}
	return ""
}

func syncInputDesktop() {
	if !serviceWorkerMode.Load() {
		return
	}
	const maximumAllowed = 0x02000000
	const desktopAllAccess = 0x01FF
	hDesk, _, err1 := procOpenInputDesktop.Call(0, 0, maximumAllowed)
	if hDesk == 0 {
		hDesk, _, err1 = procOpenInputDesktop.Call(0, 0, desktopAllAccess)
	}
	if hDesk == 0 {
		log.Printf("[service] OpenInputDesktop failed: %v", err1)
		return
	}
	defer procCloseDesktop.Call(hDesk)
	name := desktopNameOf(hDesk)
	r, _, err2 := procSetThreadDesktop.Call(hDesk)
	if r == 0 {
		log.Printf("[service] SetThreadDesktop(%s) failed: %v", name, err2)
		return
	}
	if prev, _ := lastLoggedDesktop.Load().(string); name != "" && prev != name {
		lastLoggedDesktop.Store(name)
		log.Printf("[service] switched thread desktop to %s", name)
	}
}

// withInputDesktop runs fn on a locked OS thread attached to the current input desktop (including Winlogon UAC).
func withInputDesktop(fn func()) {
	if !serviceWorkerMode.Load() {
		fn()
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	syncInputDesktop()
	fn()
}

// SendCtrlAltDel triggers the real Windows Secure Attention Sequence (Ctrl+Alt+Del)
// when running in SYSTEM service mode. Returns false in normal user mode.
func SendCtrlAltDel() bool {
	if !serviceWorkerMode.Load() {
		return false
	}
	if procSendSAS.Find() != nil {
		return false
	}
	procSendSAS.Call(0) // AsUser = FALSE (service)
	return true
}

func InstallWindowsService(exePath string, workerArgs []string) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连接 Windows 服务管理器失败（请以管理员权限运行）: %w", err)
	}
	defer m.Disconnect()

	if existing, err := m.OpenService(WindowsServiceName); err == nil {
		_, _ = existing.Control(svc.Stop)
		for i := 0; i < 20; i++ {
			st, err := existing.Query()
			if err != nil || st.State == svc.Stopped {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		_ = existing.Delete()
		_ = existing.Close()
		time.Sleep(400 * time.Millisecond)
	}

	args := append([]string{"-service-run"}, workerArgs...)
	s, err := m.CreateService(
		WindowsServiceName,
		exePath,
		mgr.Config{
			DisplayName: "XDesk Remote Desktop Host",
			Description: "XDesk 远程桌面后台服务（支持 UAC 安全桌面与锁屏交互）",
			StartType:   mgr.StartAutomatic,
		},
		args...,
	)
	if err != nil {
		return fmt.Errorf("创建 Windows 服务失败: %w", err)
	}
	defer s.Close()

	if err := s.Start(); err != nil {
		return fmt.Errorf("启动 Windows 服务失败: %w", err)
	}
	return nil
}

func UninstallWindowsService() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连接 Windows 服务管理器失败（请以管理员权限运行）: %w", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(WindowsServiceName)
	if err != nil {
		return nil
	}
	defer s.Close()

	_, _ = s.Control(svc.Stop)
	for i := 0; i < 25; i++ {
		st, err := s.Query()
		if err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := s.Delete(); err != nil {
		return fmt.Errorf("卸载 Windows 服务失败: %w", err)
	}
	return nil
}

type xdeskWindowsService struct {
	workerArgs []string
}

func quoteWinArg(s string) string {
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\"") {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func spawnWorkerInSession(sessionID uint32, exePath string, workerArgs []string) (windows.Handle, error) {
	var curTok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_ADJUST_SESSIONID, &curTok); err != nil {
		return 0, err
	}
	defer curTok.Close()

	var dupTok windows.Token
	if err := windows.DuplicateTokenEx(curTok, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &dupTok); err != nil {
		return 0, err
	}
	defer dupTok.Close()

	if err := windows.SetTokenInformation(dupTok, windows.TokenSessionId, (*byte)(unsafe.Pointer(&sessionID)), uint32(unsafe.Sizeof(sessionID))); err != nil {
		return 0, err
	}

	parts := make([]string, 0, len(workerArgs)+2)
	parts = append(parts, quoteWinArg(exePath), "-service-worker")
	for _, a := range workerArgs {
		parts = append(parts, quoteWinArg(a))
	}
	cmdLine, err := syscall.UTF16PtrFromString(strings.Join(parts, " "))
	if err != nil {
		return 0, err
	}
	desktop, _ := syscall.UTF16PtrFromString(`winsta0\default`)

	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Desktop = desktop
	var pi windows.ProcessInformation

	const createNoWindow = 0x08000000
	r, _, callErr := procCreateProcessAsUserW.Call(
		uintptr(dupTok),
		0,
		uintptr(unsafe.Pointer(cmdLine)),
		0,
		0,
		0,
		createNoWindow,
		0,
		0,
		uintptr(unsafe.Pointer(&si)),
		uintptr(unsafe.Pointer(&pi)),
	)
	if r == 0 {
		return 0, callErr
	}
	_ = windows.CloseHandle(pi.Thread)
	return pi.Process, nil
}

func (ws *xdeskWindowsService) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.StartPending}

	exePath, err := os.Executable()
	if err != nil {
		log.Printf("[service] resolve exe failed: %v", err)
		return false, 1
	}

	status <- svc.Status{State: svc.Running, Accepts: accepted}

	var child windows.Handle
	var childSession uint32 = 0xFFFFFFFF
	stopChild := func() {
		if child != 0 {
			_ = windows.TerminateProcess(child, 0)
			_, _ = windows.WaitForSingleObject(child, 3000)
			_ = windows.CloseHandle(child)
			child = 0
		}
		childSession = 0xFFFFFFFF
	}
	defer stopChild()

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				stopChild()
				return false, 0
			}
		case <-ticker.C:
			sidRaw, _, _ := procWTSGetActiveConsole.Call()
			sid := uint32(sidRaw)
			if sid == 0xFFFFFFFF {
				continue
			}
			needSpawn := child == 0 || childSession != sid
			if !needSpawn && child != 0 {
				var code uint32
				if err := windows.GetExitCodeProcess(child, &code); err == nil && code != 259 { // STILL_ACTIVE = 259
					needSpawn = true
				}
			}
			if needSpawn {
				stopChild()
				h, err := spawnWorkerInSession(sid, exePath, ws.workerArgs)
				if err != nil {
					log.Printf("[service] spawn worker in session %d failed: %v", sid, err)
					continue
				}
				child = h
				childSession = sid
			}
		}
	}
}

func RunAsWindowsService(workerArgs []string) error {
	return svc.Run(WindowsServiceName, &xdeskWindowsService{workerArgs: workerArgs})
}
