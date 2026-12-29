//go:build windows

package winservice

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"xdesk/server/internal/hostcredential"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

var (
	serviceWorkerMode atomic.Bool

	user32                         = windows.NewLazySystemDLL("user32.dll")
	procLockWorkStation            = user32.NewProc("LockWorkStation")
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

// InitLog keeps privileged service logging in the protected ProgramData directory.
func InitLog() {
	log.SetOutput(&serviceLogWriter{})
}

type xdeskWindowsService struct {
	workerArgs []string
	deviceID   string
	prepare    func(context.Context) (string, error)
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
func EncoderPreference(path string) string {
	preference := os.Getenv("XDESK_ENCODER")
	if serviceWorkerMode.Load() && filepath.IsAbs(path) {
		_ = WithSessionUser(func() error {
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
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan string, 1)
	go func(prepare func(context.Context) (string, error), done chan<- string) {
		ref, err := prepare(ctx)
		if err != nil {
			log.Printf("[service] worker unavailable; sign in and repair the service: %v", err)
			return
		}
		done <- ref
	}(ws.prepare, ready)
	ws.prepare = nil

	var credential string
	var watch <-chan time.Time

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
		case credential = <-ready:
			ready = nil
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			watch = ticker.C
		case <-watch:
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
				h, err := spawnWorkerInSession(sid, exePath, append(args, "-service-credential", credential))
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

func Run(workerArgs []string, binding Binding, credential string, enroll Enroll) error {
	ws := &xdeskWindowsService{workerArgs: workerArgs, deviceID: binding.DeviceID}
	ws.prepare = func(ctx context.Context) (string, error) {
		return binding.workerCredential(ctx, credential, enroll, func(value string) (string, error) {
			return migrateWindowsServiceCredential(ctx, binding, credential, value)
		})
	}
	return svc.Run(Name, ws)
}

// Replace the legacy SCM login only if it still names the installation that
// initiated enrollment. No worker is started until the new reference is durable.
func migrateWindowsServiceCredential(ctx context.Context, binding Binding, oldRef, value string) (string, error) {
	server, device, settings, oldToken := binding.Server, binding.DeviceID, binding.SettingsPath, binding.Token
	scoped, _ := SplitCredential(value)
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
	s, err := m.OpenService(Name)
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
	ref, err := createServiceCredential(value)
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
