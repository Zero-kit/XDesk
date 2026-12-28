//go:build windows

package stream

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func openClipboardSource(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		windows.CloseHandle(handle)
		return nil, err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		windows.CloseHandle(handle)
		return nil, errors.New("clipboard source must be a regular file")
	}
	return os.NewFile(uintptr(handle), path), nil
}

func newClipboardStagingDir() (string, error) {
	identity, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	if !identity.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		return os.MkdirTemp("", "xdesk-clipboard-")
	}
	// The SYSTEM worker owns the staging directory. Explorer in the worker's
	// interactive session needs read access to paste into the user's folder.
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return "", err
	}
	var userToken windows.Token
	if err := windows.WTSQueryUserToken(session, &userToken); err != nil {
		return "", err
	}
	defer userToken.Close()
	user, err := userToken.GetTokenUser()
	if err != nil {
		return "", err
	}
	dacl, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FRFX;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return "", err
	}
	id, err := newClipboardID()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(os.TempDir(), "xdesk-clipboard-"+id)
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return "", err
	}
	attributes := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: dacl}
	if err := windows.CreateDirectory(path, &attributes); err != nil {
		return "", err
	}
	return dir, nil
}
