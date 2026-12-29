// Package consoleuser selects a non-elevated Windows console identity for
// host tools. It never uses the service process token for interactive work.
package consoleuser

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const disableMaxPrivilege = 0x1

var procCreateRestrictedToken = windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken")

// A service must never pass its own token or environment to an interactive shell.
func Token(service bool) (windows.Token, error) {
	var token windows.Token

	if service {
		sid := windows.WTSGetActiveConsoleSessionId()
		if sid == 0xffffffff {
			return 0, errors.New("no_console_user")
		}
		if err := windows.WTSQueryUserToken(sid, &token); err != nil {
			return 0, fmt.Errorf("console user: %w", err)
		}
	} else if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE|windows.TOKEN_ASSIGN_PRIMARY, &token); err != nil {
		return 0, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		user, err := token.GetTokenUser()
		if err != nil {
			token.Close()
			return 0, err
		}
		if user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) || user.User.Sid.IsWellKnown(windows.WinLocalServiceSid) || user.User.Sid.IsWellKnown(windows.WinNetworkServiceSid) {
			break
		}
		var elevated, n uint32
		if err := windows.GetTokenInformation(token, windows.TokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &n); err != nil {
			token.Close()
			return 0, err
		}
		if elevated == 0 {
			return token, nil
		}
		if attempt == 1 {
			break
		}
		limited, err := token.GetLinkedToken()
		if err != nil {
			if !service {
				defer token.Close()
				return restrictShellToken(token)
			}
			break
		}
		token.Close()
		token = limited
	}
	token.Close()
	return 0, errors.New("terminal_token")
}

// Accounts without a split UAC token still need an unelevated shell.
func restrictShellToken(token windows.Token) (windows.Token, error) {
	admin, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return 0, err
	}
	deny := windows.SIDAndAttributes{Sid: admin}
	var limited windows.Token
	ok, _, callErr := procCreateRestrictedToken.Call(
		uintptr(token), disableMaxPrivilege, 1, uintptr(unsafe.Pointer(&deny)),
		0, 0, 0, 0, uintptr(unsafe.Pointer(&limited)),
	)
	runtime.KeepAlive(admin)
	if ok == 0 {
		return 0, fmt.Errorf("restrict terminal token: %w", callErr)
	}
	medium, err := windows.CreateWellKnownSid(windows.WinMediumLabelSid)
	if err == nil {
		label := windows.Tokenmandatorylabel{Label: windows.SIDAndAttributes{
			Sid: medium, Attributes: windows.SE_GROUP_INTEGRITY,
		}}
		err = windows.SetTokenInformation(limited, windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&label)), label.Size())
	}
	if err != nil {
		limited.Close()
		return 0, fmt.Errorf("set terminal token integrity: %w", err)
	}
	return limited, nil
}

// Also fail closed if a privileged identity starts the executable without
// -service-worker. Such a process must not silently fall back to its own ACL.
var PrivilegedProcess = sync.OnceValue(func() bool {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return true
	}
	sid := user.User.Sid
	return sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinLocalServiceSid) || sid.IsWellKnown(windows.WinNetworkServiceSid)
})
