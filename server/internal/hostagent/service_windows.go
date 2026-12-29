//go:build windows

package hostagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
	"xdesk/server/internal/endpointkey"

	"xdesk/server/internal/hostcredential"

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
	sasDLL                         = windows.NewLazySystemDLL("sas.dll")
	procWTSGetActiveConsole        = kernel32Svc.NewProc("WTSGetActiveConsoleSessionId")
	procWTSQuerySessionInformation = wtsapi32Svc.NewProc("WTSQuerySessionInformationW")
	procWTSQueryUserToken          = wtsapi32Svc.NewProc("WTSQueryUserToken")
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
	log.SetOutput(&serviceLogWriter{})
}

// EnableServiceInputDesktop enables automatic switching to the active input desktop
// (including Winlogon / UAC Secure Desktop) when running as a SYSTEM service worker.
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

func InstallWindowsService(exePath string, workerArgs []string, token, key string) error {
	if !endpointkey.Valid(key) {
		return errServiceBinding
	}
	args := append([]string{"-service-run"}, workerArgs...)
	fields, err := serviceCommandFields(args)
	if err != nil || fields["-token"] != 0 || fields["-service-credential"] != 0 || fields["-id"] == 0 || !hostcredential.ForDevice(token, args[fields["-id"]]) {
		return errServiceBinding
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return elevateServiceChange(exePath, serviceElevationRequest{Args: workerArgs, Token: token, EndpointKey: key})
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf(hostText("请以管理员权限运行 XDesk: %w", "Run XDesk as administrator: %w"), err)
	}
	defer m.Disconnect()
	unlock, err := lockServiceConfiguration()
	if err != nil {
		return err
	}
	defer unlock()
	ref, err := createServiceCredential(packServiceCredential(token, key))
	if err != nil {
		return err
	}
	args = append([]string{"-service-run", "-service-credential", ref}, workerArgs...)
	existing, err := m.OpenService(WindowsServiceName)
	if err == windows.ERROR_SERVICE_DOES_NOT_EXIST {
		s, err := m.CreateService(WindowsServiceName, exePath, mgr.Config{DisplayName: "XDesk Remote Desktop Host", Description: hostText("XDesk 远程桌面后台服务（支持 UAC 安全桌面与锁屏交互）", "XDesk remote desktop service (UAC and lock screen support)"), StartType: mgr.StartAutomatic}, args...)
		if err != nil {
			removeServiceCredential(ref)
			return err
		}
		defer s.Close()
		if err = startWindowsService(s); err != nil {
			if s.Delete() == nil {
				removeServiceCredential(ref)
			}
		}
		return err
	}
	if err != nil {
		removeServiceCredential(ref)
		return err
	}
	defer existing.Close()
	old, err := existing.Config()
	if err != nil {
		removeServiceCredential(ref)
		return err
	}
	cmd := windows.ComposeCommandLine(append([]string{exePath}, args...))
	return applyWindowsServiceCredential(existing, old.BinaryPathName, cmd, ref, false)
}

func commandCredential(command string) string {
	argv, err := windows.DecomposeCommandLine(command)
	if err != nil || len(argv) < 2 {
		return ""
	}
	fields, err := serviceCommandFields(argv[1:])
	if index := fields["-service-credential"]; err == nil && index != 0 {
		return argv[1+index]
	}
	return ""
}

func applyWindowsServiceCredential(s *mgr.Service, old, next, newRef string, syncOnly bool) error {
	err := applyWindowsServiceCommand(s, old, next, syncOnly)
	if err == nil {
		if oldRef := commandCredential(old); oldRef != commandCredential(next) {
			removeServiceCredential(oldRef)
		}
	} else if newRef != "" {
		// If rollback itself failed, the SCM may still refer to the new file.
		if config, configErr := s.Config(); configErr == nil && commandCredential(config.BinaryPathName) != newRef {
			removeServiceCredential(newRef)
		}
	}
	return err
}

func SyncWindowsService(exePath string, binding ServiceBinding) error {
	if !endpointkey.Valid(binding.EndpointKey) || !hostcredential.ForDevice(binding.Token, binding.DeviceID) {
		return errServiceBinding
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	unlock, err := lockServiceConfiguration()
	if err != nil {
		return err
	}
	defer unlock()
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
	scope := serviceAccountIdentityPath(binding.Server, binding.Token, binding.SettingsPath)
	legacyScope := serviceIdentityPath(binding.Server, binding.Token, binding.SettingsPath)
	if binding.DeviceID == "" || readBoundServiceDeviceID(scope, legacyScope, "") != binding.DeviceID {
		return errServiceBinding
	}
	var newRef string
	next, err := binding.syncArgs(argv[1:], readServiceCredential, func(token string) (string, error) {
		var err error
		newRef, err = createServiceCredential(token)
		return newRef, err
	})
	if err != nil || next == nil {
		return err
	}
	cmd := windows.ComposeCommandLine(append([]string{exePath}, next...))
	return applyWindowsServiceCredential(s, old.BinaryPathName, cmd, newRef, true)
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
	if !windows.GetCurrentProcessToken().IsElevated() {
		exePath, err := os.Executable()
		if err != nil {
			return err
		}
		return elevateServiceChange(exePath, serviceElevationRequest{Uninstall: true})
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf(hostText("连接 Windows 服务管理器失败（请以管理员权限运行）: %w", "Cannot connect to Windows Service Manager. Run as administrator: %w"), err)
	}
	defer m.Disconnect()
	unlock, err := lockServiceConfiguration()
	if err != nil {
		return err
	}
	defer unlock()

	s, err := m.OpenService(WindowsServiceName)
	if err != nil {
		return nil
	}
	defer s.Close()

	config, _ := s.Config()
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
	removeServiceCredential(commandCredential(config.BinaryPathName))
	return nil
}

type xdeskWindowsService struct {
	workerArgs []string
	deviceID   string
	credential string
	migrate    func(context.Context) (string, error)
}

func quoteWinArg(s string) string {
	return syscall.EscapeArg(s)
}

func readServiceDeviceID(path, previous string) string {
	return readServiceSetting(path, previous, decodeServiceDeviceID)
}

func readBoundServiceDeviceID(path, legacyPath, previous string) string {
	if path == "" {
		return previous
	}
	if id := readServiceDeviceID(path, ""); id != "" {
		return id
	}
	if legacyPath != "" && legacyPath != path {
		return readServiceDeviceID(legacyPath, previous)
	}
	return previous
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

const serviceStopEventPrefix = `Global\XDesk.WorkerStop.`

type serviceWorkerProcess struct {
	process windows.Handle
	stop    windows.Handle
}

func (child *serviceWorkerProcess) shutdown() {
	if child.process == 0 {
		return
	}
	defer func() {
		_ = windows.CloseHandle(child.stop)
		_ = windows.CloseHandle(child.process)
		*child = serviceWorkerProcess{}
	}()
	if result, _ := windows.WaitForSingleObject(child.process, 0); result == windows.WAIT_OBJECT_0 {
		return
	}
	if err := windows.SetEvent(child.stop); err == nil {
		if result, err := windows.WaitForSingleObject(child.process, 5000); err == nil && result == windows.WAIT_OBJECT_0 {
			return
		}
	} else {
		log.Printf("[service] could not signal worker shutdown: %v", err)
	}
	log.Printf("[service] worker shutdown deadline exceeded")
	_ = windows.TerminateProcess(child.process, 1)
	_, _ = windows.WaitForSingleObject(child.process, 1000)
}

func createServiceWorkerEvent() (windows.Handle, string, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return 0, "", err
	}
	name := serviceStopEventPrefix + hex.EncodeToString(nonce[:])
	security, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)")
	if err != nil {
		return 0, "", err
	}
	attributes := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: security}
	handle, err := windows.CreateEvent(&attributes, 1, 0, windows.StringToUTF16Ptr(name))
	if err != nil {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		return 0, "", err
	}
	return handle, name, nil
}

func spawnWorkerInSession(sessionID uint32, exePath string, workerArgs []string) (serviceWorkerProcess, error) {
	var curTok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_ADJUST_SESSIONID, &curTok); err != nil {
		return serviceWorkerProcess{}, err
	}
	defer curTok.Close()

	var dupTok windows.Token
	if err := windows.DuplicateTokenEx(curTok, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &dupTok); err != nil {
		return serviceWorkerProcess{}, err
	}
	defer dupTok.Close()

	if err := windows.SetTokenInformation(dupTok, windows.TokenSessionId, (*byte)(unsafe.Pointer(&sessionID)), uint32(unsafe.Sizeof(sessionID))); err != nil {
		return serviceWorkerProcess{}, err
	}

	stop, eventName, err := createServiceWorkerEvent()
	if err != nil {
		return serviceWorkerProcess{}, err
	}
	started := false
	defer func() {
		if !started {
			_ = windows.CloseHandle(stop)
		}
	}()
	parts := make([]string, 0, len(workerArgs)+4)
	parts = append(parts, quoteWinArg(exePath), "-service-worker", "-service-stop-event", quoteWinArg(eventName))
	for _, a := range workerArgs {
		parts = append(parts, quoteWinArg(a))
	}
	cmdLine, err := syscall.UTF16PtrFromString(strings.Join(parts, " "))
	if err != nil {
		return serviceWorkerProcess{}, err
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
		return serviceWorkerProcess{}, callErr
	}
	_ = windows.CloseHandle(pi.Thread)
	started = true
	return serviceWorkerProcess{process: pi.Process, stop: stop}, nil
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

	var child serviceWorkerProcess
	var childSession uint32 = 0xFFFFFFFF
	defer child.shutdown()

	// SCM must receive Running before we can wait for network connectivity.
	// A failed legacy enrollment stays idle until desktop sync or repair.
	var migration chan string
	if ws.migrate != nil {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		migration = make(chan string, 1)
		go func(migrate func(context.Context) (string, error), done chan<- string) {
			ref, err := migrate(ctx)
			if err != nil {
				log.Printf("[service] device enrollment failed; sign in and repair the service: %v", err)
				return
			}
			done <- ref
		}(ws.migrate, migration)
		ws.migrate = nil
	}

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case c, ok := <-req:
			if !ok {
				return false, 0
			}
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending, WaitHint: 6000}
				return false, 0
			}
		case ref := <-migration:
			migration = nil
			ws.credential = ref
		case <-ticker.C:
			if ws.credential == "" {
				continue
			}
			sidRaw, _, _ := procWTSGetActiveConsole.Call()
			sid := uint32(sidRaw)
			if sid == 0xFFFFFFFF {
				continue
			}
			needSpawn := child.process == 0 || childSession != sid
			if !needSpawn {
				var code uint32
				if err := windows.GetExitCodeProcess(child.process, &code); err == nil && code != 259 { // STILL_ACTIVE = 259
					needSpawn = true
				}
			}
			if needSpawn {
				child.shutdown()
				args := serviceWorkerDeviceArgs(ws.workerArgs, ws.deviceID)
				h, err := spawnWorkerInSession(sid, exePath, append(args, "-service-credential", ws.credential))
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

func RunAsWindowsService(workerArgs []string, serverURL, token, settingsPath, deviceID, credential string) error {
	ws := &xdeskWindowsService{workerArgs: workerArgs, deviceID: deviceID}
	if credential != "" && hostcredential.ForDevice(token, deviceID) {
		ws.credential = credential
	} else {
		ws.migrate = func(ctx context.Context) (string, error) {
			scoped := token
			if !hostcredential.ForDevice(scoped, deviceID) {
				var err error
				scoped, err = enrollHost(ctx, serverURL, deviceID, token)
				if err != nil {
					return "", err
				}
			}
			return migrateWindowsServiceCredential(ctx, serverURL, deviceID, settingsPath, token, credential, scoped)
		}
	}
	return svc.Run(WindowsServiceName, ws)
}

// Replace the legacy SCM login only if it still names the installation that
// initiated enrollment. No worker is started until the new reference is durable.
func migrateWindowsServiceCredential(ctx context.Context, server, device, settings, oldToken, oldRef, scoped string) (string, error) {
	if !hostcredential.ForDevice(scoped, device) {
		return "", errServiceBinding
	}
	unlock, err := lockServiceConfiguration()
	if err != nil {
		return "", err
	}
	defer unlock()
	if err = ctx.Err(); err != nil {
		return "", err
	}
	m, err := mgr.Connect()
	if err != nil {
		return "", err
	}
	defer m.Disconnect()
	s, err := m.OpenService(WindowsServiceName)
	if err != nil {
		return "", err
	}
	defer s.Close()
	config, err := s.Config()
	if err != nil {
		return "", err
	}
	argv, err := windows.DecomposeCommandLine(config.BinaryPathName)
	if err != nil || len(argv) < 2 {
		return "", errServiceBinding
	}
	args := argv[1:]
	fields, err := serviceCommandFields(args)
	if err != nil || fields["-server"] == 0 || args[fields["-server"]] != server || fields["-id"] == 0 || args[fields["-id"]] != device {
		return "", errServiceBinding
	}
	if settings != "" && (fields["-port-forward-settings"] == 0 || args[fields["-port-forward-settings"]] != settings || serviceAccountIdentityPath(server, oldToken, settings) != serviceAccountIdentityPath(server, scoped, settings)) {
		return "", errServiceBinding
	}
	i := fields["-service-credential"]
	if oldRef != "" {
		if i == 0 || args[i] != oldRef || fields["-token"] != 0 {
			return "", errServiceBinding
		}
	} else {
		if i != 0 || fields["-token"] == 0 || args[fields["-token"]] != oldToken {
			return "", errServiceBinding
		}
		i = fields["-token"]
	}
	ref, err := createServiceCredential(scoped)
	if err != nil {
		return "", err
	}
	args[i-1], args[i] = "-service-credential", ref
	if err = setServiceCommand(s, windows.ComposeCommandLine(argv)); err != nil {
		removeServiceCredential(ref)
		return "", err
	}
	removeServiceCredential(oldRef)
	return ref, nil
}

// The SCM can terminate the service without delivering Stop. Hold a process
// handle (not a PID poll) so an orphan worker cannot keep a software device.
func WatchServiceParent(stop func(), eventName string) error {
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
	handles := []windows.Handle{parent}
	if eventName != "" {
		nonce, ok := strings.CutPrefix(eventName, serviceStopEventPrefix)
		if _, err := hex.DecodeString(nonce); !ok || len(nonce) != 32 || err != nil {
			_ = windows.CloseHandle(parent)
			return fmt.Errorf("invalid service worker stop event")
		}
		event, err := windows.OpenEvent(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(eventName))
		if err != nil {
			_ = windows.CloseHandle(parent)
			return err
		}
		handles = append(handles, event)
	}
	go func() {
		_, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		for _, handle := range handles {
			_ = windows.CloseHandle(handle)
		}
		if err != nil {
			log.Printf("[service] worker shutdown wait failed: %v", err)
		}
		stop()
		// A hung driver or capture shutdown must not keep the worker alive.
		time.Sleep(8 * time.Second)
		os.Exit(1)
	}()
	return nil
}
