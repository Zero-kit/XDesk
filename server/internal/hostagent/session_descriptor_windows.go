//go:build windows

package hostagent

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/windows"
)

var procImpersonateSessionUser = advapi32Svc.NewProc("ImpersonateLoggedOnUser")

// The service worker publishes in the interactive user's profile with that
// user's permissions. In particular, rename and cleanup run under that token.
func withSessionDescriptorUser(run func() error) error {
	process := windows.GetCurrentProcessToken()
	user, err := process.GetTokenUser()
	if err != nil {
		return err
	}
	if !user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		return run()
	}
	var sessionID uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &sessionID); err != nil {
		return err
	}
	return withInteractiveSessionUser(sessionID, run)
}

func withInteractiveSessionUser(sessionID uint32, run func() error) error {
	var userToken windows.Token
	if err := windows.WTSQueryUserToken(sessionID, &userToken); err != nil {
		return err
	}
	defer userToken.Close()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	result, _, callErr := procImpersonateSessionUser.Call(uintptr(userToken))
	if result == 0 {
		return callErr
	}
	defer func() {
		if err := windows.RevertToSelf(); err != nil {
			log.Fatalf("[service] could not restore worker identity: %v", err)
		}
	}()
	return run()
}

func createSessionDescriptor(dir string) (*os.File, error) {
	var token windows.Token
	err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &token)
	if err != nil {
		if err != windows.ERROR_NO_TOKEN {
			return nil, err
		}
		token = windows.GetCurrentProcessToken()
	} else {
		defer token.Close()
	}
	user, err := token.GetTokenUser()
	if err != nil {
		return nil, err
	}
	attributes, err := windowsFileSecurity("D:P(A;;FA;;;SY)(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return nil, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	name := filepath.Join(dir, ".host-sessions-"+hex.EncodeToString(id[:]))
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_WRITE, 0, attributes,
		windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), name), nil
}
