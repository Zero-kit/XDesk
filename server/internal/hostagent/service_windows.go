//go:build windows

package hostagent

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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

	advapi32Svc                    = windows.NewLazySystemDLL("advapi32.dll")
	kernel32Svc                    = windows.NewLazySystemDLL("kernel32.dll")
	wtsapi32Svc                    = windows.NewLazySystemDLL("wtsapi32.dll")
	userenvSvc                     = windows.NewLazySystemDLL("userenv.dll")
	sasDLL                         = windows.NewLazySystemDLL("sas.dll")
	procWTSGetActiveConsole        = kernel32Svc.NewProc("WTSGetActiveConsoleSessionId")
	procWTSQuerySessionInformation = wtsapi32Svc.NewProc("WTSQuerySessionInformationW")
	procWTSQueryUserToken          = wtsapi32Svc.NewProc("WTSQueryUserToken")
	procGetUserProfileDirectory    = userenvSvc.NewProc("GetUserProfileDirectoryW")
	procOpenInputDesktop           = user32.NewProc("OpenInputDesktop")
	procSetThreadDesktop           = user32.NewProc("SetThreadDesktop")
	procCloseDesktop               = user32.NewProc("CloseDesktop")
	procGetUserObjectInfoW         = user32.NewProc("GetUserObjectInformationW")
	procSendSAS                    = sasDLL.NewProc("SendSAS")
	procCreateProcessAsUserW       = advapi32Svc.NewProc("CreateProcessAsUserW")
	lastLoggedDesktop              atomic.Value
)

// InitServiceLog keeps privileged service logging in the protected ProgramData directory.
func InitServiceLog() {
	file, err := openServiceLog()
	if err != nil {
		log.Printf("[service] secure log unavailable: %v", err)
		return
	}
	log.SetOutput(file)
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

// Both interactive hosts and service workers must identify the input desktop
// before overlapping captures. Only a worker explicitly attaches a child to it.
func activeInputDesktopName() string {
	const maximumAllowed = 0x02000000
	const desktopAllAccess = 0x01FF
	hDesk, _, _ := procOpenInputDesktop.Call(0, 0, maximumAllowed)
	if hDesk == 0 {
		hDesk, _, _ = procOpenInputDesktop.Call(0, 0, desktopAllAccess)
	}
	if hDesk == 0 {
		return ""
	}
	defer procCloseDesktop.Call(hDesk)
	return desktopNameOf(hDesk)
}

// startProcessOnDesktop launches a child process (such as ffmpeg.exe) explicitly attached to
// winsta0\<desktop> (e.g. winsta0\Winlogon) so DXGI ddagrab can capture the UAC Secure Desktop.
func startProcessOnDesktop(ctx context.Context, exe string, args []string, desktop string) (io.ReadCloser, io.ReadCloser, func(), error) {
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, nil, nil, err
	}
	_ = windows.SetHandleInformation(windows.Handle(stdoutW.Fd()), windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT)
	_ = windows.SetHandleInformation(windows.Handle(stderrW.Fd()), windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT)
	_ = windows.SetHandleInformation(windows.Handle(stdoutR.Fd()), windows.HANDLE_FLAG_INHERIT, 0)
	_ = windows.SetHandleInformation(windows.Handle(stderrR.Fd()), windows.HANDLE_FLAG_INHERIT, 0)

	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteWinArg(exe))
	for _, a := range args {
		parts = append(parts, quoteWinArg(a))
	}
	cmdLine, err := syscall.UTF16PtrFromString(strings.Join(parts, " "))
	if err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		return nil, nil, nil, err
	}
	deskUTF16, err := syscall.UTF16PtrFromString(`winsta0\` + desktop)
	if err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		return nil, nil, nil, err
	}

	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Desktop = deskUTF16
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdOutput = windows.Handle(stdoutW.Fd())
	si.StdErr = windows.Handle(stderrW.Fd())

	var pi windows.ProcessInformation
	const createNoWindow = 0x08000000
	err = windows.CreateProcess(nil, cmdLine, nil, nil, true, createNoWindow, nil, nil, &si, &pi)
	_ = stdoutW.Close()
	_ = stderrW.Close()
	if err != nil {
		_ = stdoutR.Close()
		_ = stderrR.Close()
		return nil, nil, nil, err
	}
	_ = windows.CloseHandle(pi.Thread)

	done := make(chan struct{})
	watcherDone := make(chan struct{})
	terminate := sync.OnceFunc(func() { _ = windows.TerminateProcess(pi.Process, 1) })
	go func() {
		defer close(watcherDone)
		select {
		case <-ctx.Done():
			terminate()
		case <-done:
		}
	}()

	wait := sync.OnceFunc(func() {
		close(done)
		<-watcherDone
		terminate()
		_, _ = windows.WaitForSingleObject(pi.Process, 2000)
		_ = windows.CloseHandle(pi.Process)
		_ = stdoutR.Close()
		_ = stderrR.Close()
	})
	return stdoutR, stderrR, wait, nil
}

func queryActiveConsoleUserHomeDir() string {
	sidRaw, _, _ := procWTSGetActiveConsole.Call()
	sid := uint32(sidRaw)
	if sid == 0xFFFFFFFF {
		return ""
	}
	var tok windows.Token
	if r, _, _ := procWTSQueryUserToken.Call(uintptr(sid), uintptr(unsafe.Pointer(&tok))); r == 0 || tok == 0 {
		return ""
	}
	defer tok.Close()

	var buf [512]uint16
	size := uint32(len(buf))
	if r, _, _ := procGetUserProfileDirectory.Call(uintptr(tok), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); r == 0 {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf[:]))
}

// activeUserHomeDir resolves the active console user's real profile directory
// (e.g. C:\Users\Alice) instead of LocalSystem's systemprofile directory.
func activeUserHomeDir() string {
	if !serviceWorkerMode.Load() {
		return ""
	}
	return queryActiveConsoleUserHomeDir()
}

func sessionLocked(sid uint32) bool {
	// WTSINFOEXW Level 1's union is aligned to 8 bytes on Windows.
	var info *struct{ Level, Padding, SessionID, State, Flags uint32 }
	var size uint32
	const sessionInfoEx = 25
	ok, _, _ := procWTSQuerySessionInformation.Call(0, uintptr(sid), sessionInfoEx, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || info == nil {
		return false
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(info)))
	return uintptr(size) >= unsafe.Sizeof(*info) && info.Level == 1 && info.SessionID == sid && info.Flags == 0 // WTS_SESSIONSTATE_LOCK
}

func LockWorkstation() error {
	service := serviceWorkerMode.Load()
	var sid uint32
	if service {
		raw, _, _ := procWTSGetActiveConsole.Call()
		sid = uint32(raw)
		if sid == 0xffffffff {
			return fmt.Errorf("no interactive console session")
		}
	} else if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &sid); err != nil {
		return err
	}
	locked := func() bool { return sessionLocked(sid) }
	if locked() {
		return nil
	}
	if service {
		if !lockActiveUserWorkstation(sid) {
			return fmt.Errorf("could not launch LockWorkStation in session %d", sid)
		}
	} else if ok, _, err := procLockWorkStation.Call(); ok == 0 {
		return fmt.Errorf("LockWorkStation: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return verifySessionLock(ctx, locked)
}

// LocalSystem must invoke LockWorkStation in the interactive user's session.
func lockActiveUserWorkstation(sid uint32) bool {
	var tok windows.Token
	if r, _, _ := procWTSQueryUserToken.Call(uintptr(sid), uintptr(unsafe.Pointer(&tok))); r == 0 || tok == 0 {
		return false
	}
	defer tok.Close()

	var primaryTok windows.Token
	if err := windows.DuplicateTokenEx(tok, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &primaryTok); err != nil {
		return false
	}
	defer primaryTok.Close()

	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return false
	}
	executable := filepath.Join(systemDir, "rundll32.exe")
	application, err := syscall.UTF16PtrFromString(executable)
	if err != nil {
		return false
	}
	cmdLine, err := syscall.UTF16PtrFromString(quoteWinArg(executable) + " " +
		quoteWinArg(filepath.Join(systemDir, "user32.dll")) + ",LockWorkStation")
	if err != nil {
		return false
	}
	desktop, _ := syscall.UTF16PtrFromString(`winsta0\default`)
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Desktop = desktop
	var pi windows.ProcessInformation
	const createNoWindow = 0x08000000
	r, _, _ := procCreateProcessAsUserW.Call(
		uintptr(primaryTok),
		uintptr(unsafe.Pointer(application)),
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
		return false
	}
	_ = windows.CloseHandle(pi.Thread)
	_ = windows.CloseHandle(pi.Process)
	return true
}

func canSendCtrlAltDel() bool {
	return serviceWorkerMode.Load() && procSendSAS.Find() == nil
}

// SendCtrlAltDel triggers the real Windows Secure Attention Sequence (Ctrl+Alt+Del)
// when running in SYSTEM service mode. Returns false in normal user mode.
func SendCtrlAltDel() bool {
	if !canSendCtrlAltDel() {
		return false
	}
	procSendSAS.Call(0) // AsUser = FALSE (service)
	return true
}

func waitServiceState(s *mgr.Service, target svc.State) error {
	for i := 0; i < 75; i++ {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == target {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf(hostText("等待系统服务状态 %d 超时", "Timed out waiting for service state %d"), target)
}

func setServiceCommand(s *mgr.Service, cmd string) error {
	ptr, err := windows.UTF16PtrFromString(cmd)
	if err != nil {
		return err
	}
	return windows.ChangeServiceConfig(s.Handle, windows.SERVICE_NO_CHANGE, windows.SERVICE_NO_CHANGE, windows.SERVICE_NO_CHANGE, ptr, nil, nil, nil, nil, nil, nil)
}

func startWindowsService(s *mgr.Service) error {
	if err := s.Start(); err != nil {
		return err
	}
	return waitServiceState(s, svc.Running)
}

func InstallWindowsService(exePath string, workerArgs []string) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf(hostText("请以管理员权限运行 XDesk: %w", "Run XDesk as administrator: %w"), err)
	}
	defer m.Disconnect()
	args := append([]string{"-service-run"}, workerArgs...)
	existing, err := m.OpenService(WindowsServiceName)
	if err == windows.ERROR_SERVICE_DOES_NOT_EXIST {
		s, err := m.CreateService(WindowsServiceName, exePath, mgr.Config{DisplayName: "XDesk Remote Desktop Host", Description: hostText("XDesk 远程桌面后台服务（支持 UAC 安全桌面与锁屏交互）", "XDesk remote desktop service (UAC and lock screen support)"), StartType: mgr.StartAutomatic}, args...)
		if err != nil {
			return err
		}
		defer s.Close()
		return startWindowsService(s)
	}
	if err != nil {
		return err
	}
	defer existing.Close()
	old, err := existing.Config()
	if err != nil {
		return err
	}
	cmd := windows.ComposeCommandLine(append([]string{exePath}, args...))
	return applyWindowsServiceCommand(existing, old.BinaryPathName, cmd, false)
}

func SyncWindowsService(exePath string, binding ServiceBinding) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(WindowsServiceName)
	if err != nil {
		return err
	}
	defer s.Close()
	old, err := s.Config()
	if err != nil {
		return err
	}
	argv, err := windows.DecomposeCommandLine(old.BinaryPathName)
	if err != nil || len(argv) < 2 || !strings.EqualFold(argv[0], exePath) {
		return errServiceBinding
	}
	next, err := binding.syncArgs(argv[1:])
	if err != nil || next == nil {
		return err
	}
	scope := serviceAccountIdentityPath(binding.Server, binding.Token, binding.SettingsPath)
	if readServiceDeviceID(scope, "") != binding.DeviceID {
		return errServiceBinding
	}
	cmd := windows.ComposeCommandLine(append([]string{exePath}, next...))
	return applyWindowsServiceCommand(s, old.BinaryPathName, cmd, true)
}

func applyWindowsServiceCommand(existing *mgr.Service, oldCommand, cmd string, syncOnly bool) error {
	if syncOnly {
		latest, err := existing.Config()
		if err != nil || latest.BinaryPathName != oldCommand || latest.StartType == mgr.StartDisabled {
			return errServiceBinding
		}
	}
	st, err := existing.Query()
	if err != nil {
		return err
	}
	running := st.State == svc.Running
	if syncOnly && !running {
		return errServiceBinding
	}
	if running {
		if _, err = existing.Control(svc.Stop); err != nil {
			return err
		}
		if err = waitServiceState(existing, svc.Stopped); err != nil {
			return err
		}
	} else if st.State != svc.Stopped {
		return fmt.Errorf("%s", hostText("服务正在切换状态，请稍后重试", "Service state changing. Try again shortly"))
	}
	if err = setServiceCommand(existing, cmd); err == nil {
		err = startWindowsService(existing)
	}
	if err == nil {
		return nil
	}
	// Restore the exact SCM command line, including previously active permissions.
	if restore := setServiceCommand(existing, oldCommand); restore != nil {
		return fmt.Errorf(hostText("应用失败，恢复原配置失败: %w", "Apply and rollback failed: %w"), restore)
	}
	if running {
		if status, e := existing.Query(); e == nil && status.State != svc.Stopped {
			_, _ = existing.Control(svc.Stop)
			if e = waitServiceState(existing, svc.Stopped); e != nil {
				return fmt.Errorf(hostText("已恢复配置，请手动重启服务: %w", "Configuration restored. Restart the service manually: %w"), e)
			}
		}
		if e := startWindowsService(existing); e != nil {
			return fmt.Errorf(hostText("已恢复配置，启动原服务失败: %w", "Configuration restored but service failed to start: %w"), e)
		}
	}
	return fmt.Errorf(hostText("已恢复原服务配置: %w", "Previous service configuration restored: %w"), err)
}

func UninstallWindowsService() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf(hostText("连接 Windows 服务管理器失败（请以管理员权限运行）: %w", "Cannot connect to Windows Service Manager. Run as administrator: %w"), err)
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
		return fmt.Errorf(hostText("卸载 Windows 服务失败: %w", "Could not remove Windows service: %w"), err)
	}
	return nil
}

type xdeskWindowsService struct {
	workerArgs   []string
	identityPath string
	deviceID     string
}

func quoteWinArg(s string) string {
	return syscall.EscapeArg(s)
}

func readServiceDeviceID(path, previous string) string {
	return readServiceSetting(path, previous, decodeServiceDeviceID)
}

// The SCM command already contains the installing user's settings path.
// Read only the encoder enum, as that user, once per new capture. Changing
// the preference never restarts SCM or mutates a running capture.
func captureEncoderPreference(path string) string {
	preference := os.Getenv("XDESK_ENCODER")
	if serviceWorkerMode.Load() && filepath.IsAbs(path) {
		_ = withSessionDescriptorUser(func() error {
			preference = readServiceSetting(path, preference, decodeServiceEncoder)
			return nil
		})
	}
	return preference
}

func readServiceSetting(path, previous string, decode func(io.Reader, string) string) string {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return previous
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return previous
	}
	file := os.NewFile(uintptr(handle), path)
	defer file.Close()
	var info windows.ByHandleFileInformation
	if kind, err := windows.GetFileType(handle); err != nil || kind != windows.FILE_TYPE_DISK {
		return previous
	}
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return previous
	}
	return decode(file, previous)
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
	var childDeviceID string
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
			if ws.identityPath != "" {
				// The desktop can create its account identity after the installer
				// has restarted SCM. Read it with the interactive user's access.
				_ = withInteractiveSessionUser(sid, func() error {
					ws.deviceID = readServiceDeviceID(ws.identityPath, ws.deviceID)
					return nil
				})
			}
			needSpawn := child == 0 || childSession != sid || childDeviceID != ws.deviceID
			if !needSpawn && child != 0 {
				var code uint32
				if err := windows.GetExitCodeProcess(child, &code); err == nil && code != 259 { // STILL_ACTIVE = 259
					needSpawn = true
				}
			}
			if needSpawn {
				stopChild()
				h, err := spawnWorkerInSession(sid, exePath, serviceWorkerDeviceArgs(ws.workerArgs, ws.deviceID))
				if err != nil {
					log.Printf("[service] spawn worker in session %d failed: %v", sid, err)
					continue
				}
				child = h
				childSession = sid
				childDeviceID = ws.deviceID
			}
		}
	}
}

func RunAsWindowsService(workerArgs []string, serverURL, token, settingsPath, deviceID string) error {
	return svc.Run(WindowsServiceName, &xdeskWindowsService{
		workerArgs:   workerArgs,
		identityPath: serviceAccountIdentityPath(serverURL, token, settingsPath),
		deviceID:     deviceID,
	})
}

// The SCM can terminate the service without delivering Stop. Hold a process
// handle (not a PID poll) so an orphan worker cannot keep a software device.
func WatchServiceParent(stop func()) error {
	pid := os.Getppid()
	if pid <= 0 {
		return fmt.Errorf("service parent missing")
	}
	parent, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return err
	}
	var created, self, exit, kernel, user windows.Filetime
	if err = windows.GetProcessTimes(parent, &created, &exit, &kernel, &user); err == nil {
		err = windows.GetProcessTimes(windows.CurrentProcess(), &self, &exit, &kernel, &user)
	}
	if err != nil || created.Nanoseconds() > self.Nanoseconds() {
		windows.CloseHandle(parent)
		return fmt.Errorf("cannot verify service parent %d", pid)
	}
	go func() {
		_, _ = windows.WaitForSingleObject(parent, windows.INFINITE)
		windows.CloseHandle(parent)
		stop()
		// A hung driver or capture shutdown must not keep the worker alive.
		time.Sleep(8 * time.Second)
		os.Exit(1)
	}()
	return nil
}
