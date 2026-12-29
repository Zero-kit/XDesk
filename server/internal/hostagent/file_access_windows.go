package hostagent

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"xdesk/server/internal/hostagent/consoleuser"

	"golang.org/x/sys/windows"
)

// Also fail closed if a privileged identity starts the executable without
// -service-worker. Such a process must not silently fall back to its own ACL.
var privilegedFileProcess = sync.OnceValue(func() bool {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return true
	}
	sid := user.User.Sid
	return sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinLocalServiceSid) || sid.IsWellKnown(windows.WinNetworkServiceSid)
})

// Delayed clipboard rendering runs on independent callbacks which do not
// inherit a per-request thread token. Do not start that link in a service.
func serviceFileClipboardBlocked() bool {
	return serviceWorkerMode.Load() || privilegedFileProcess()
}

func consoleFileLogon(token windows.Token) string {
	var sid, worker, n uint32
	if windows.GetTokenInformation(token, windows.TokenSessionId, (*byte)(unsafe.Pointer(&sid)), 4, &n) != nil ||
		windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &worker) != nil || sid == 0 || sid != worker {
		return ""
	}
	active, _, _ := procWTSGetActiveConsole.Call()
	if sid != uint32(active) {
		return ""
	}
	groups, err := token.GetTokenGroups()
	if err != nil {
		return ""
	}
	for _, g := range groups.AllGroups() {
		if g.Attributes&windows.SE_GROUP_LOGON_ID == windows.SE_GROUP_LOGON_ID {
			return g.Sid.String()
		}
	}
	return ""
}

func currentFileLogon(logon string) bool {
	token, err := consoleuser.Token(serviceWorkerMode.Load())
	if err != nil {
		return false
	}
	defer token.Close()
	return consoleFileLogon(token) == logon
}

func acquireFileScope() (fileScope, error) {
	if !serviceWorkerMode.Load() {
		if privilegedFileProcess() {
			return fileScope{}, errNoFileUser
		}
		return fileScope{}, nil
	}
	// WTS console token, never the service's own token. The PTY policy
	// rejects service SIDs and replaces an elevated token with its UAC pair.
	token, err := consoleuser.Token(serviceWorkerMode.Load())
	if err != nil {
		return fileScope{}, errNoFileUser
	}
	defer token.Close()
	logon := consoleFileLogon(token)
	if logon == "" {
		return fileScope{}, errNoFileUser
	}
	var label struct {
		info windows.Tokenmandatorylabel
		sid  [68]byte // SECURITY_MAX_SID_SIZE
	}
	var size uint32
	if windows.GetTokenInformation(token, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&label)), uint32(unsafe.Sizeof(label)), &size) != nil ||
		label.info.Label.Sid == nil || !label.info.Label.Sid.IsWellKnown(windows.WinMediumLabelSid) {
		return fileScope{}, errNoFileUser
	}
	home, err := token.GetUserProfileDirectory()
	if err != nil || !filepath.IsAbs(home) {
		return fileScope{}, errNoFileUser
	}
	var impersonation windows.Token
	if windows.DuplicateTokenEx(token, windows.TOKEN_IMPERSONATE|windows.TOKEN_QUERY, nil,
		windows.SecurityImpersonation, windows.TokenImpersonation, &impersonation) != nil {
		return fileScope{}, errNoFileUser
	}
	defer impersonation.Close()
	admin, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return fileScope{}, errNoFileUser
	}
	if enabled, err := impersonation.IsMember(admin); err != nil || enabled {
		return fileScope{}, errNoFileUser
	}
	runtime.LockOSThread()
	if windows.SetThreadToken(nil, impersonation) != nil {
		runtime.UnlockOSThread()
		return fileScope{}, errNoFileUser
	}
	return fileScope{
		home: home, logon: logon,
		current: func() bool { return currentFileLogon(logon) },
		release: func() {
			// Never return a thread to the scheduler with a client identity.
			if windows.RevertToSelf() != nil {
				os.Exit(1)
			}
			runtime.UnlockOSThread()
		},
	}, nil
}

func windowsServiceWorker() bool { return serviceWorkerMode.Load() }
