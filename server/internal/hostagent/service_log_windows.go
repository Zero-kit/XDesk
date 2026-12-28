//go:build windows

package hostagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	serviceLogDirectory = "XDesk-Service-Logs"
	serviceDirectoryACL = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	serviceLogACL       = "D:P(A;;FA;;;SY)(A;;FA;;;BA)"
	serviceLogLimit     = 5 * 1024 * 1024
)

func windowsFileSecurity(sddl string) (*windows.SecurityAttributes, error) {
	descriptor, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, err
	}
	return &windows.SecurityAttributes{
		Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: descriptor,
	}, nil
}

func verifyServiceLogACL(handle windows.Handle, expected string) error {
	security, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := security.Owner()
	if err != nil {
		return err
	}
	if owner == nil || !owner.IsWellKnown(windows.WinLocalSystemSid) && !owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
		return errors.New("unexpected owner of service log location")
	}
	// Windows may mark an explicitly protected ACL as auto-inherited.
	_, acl, found := strings.Cut(security.String(), "D:")
	acl = strings.Replace(acl, "PAI(", "P(", 1)
	if !found || "D:"+acl != expected {
		return errors.New("unexpected permissions on service log location")
	}
	return nil
}

func openServiceLog() (*os.File, error) {
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(base) {
		return nil, errors.New("ProgramData path is not absolute")
	}
	dir := filepath.Join(base, serviceLogDirectory)
	dirPath, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return nil, err
	}
	dirSecurity, err := windowsFileSecurity(serviceDirectoryACL)
	if err != nil {
		return nil, err
	}
	if err := windows.CreateDirectory(dirPath, dirSecurity); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return nil, err
	}

	// Hold the verified directory without delete sharing while opening or
	// rotating its children, so the directory cannot be substituted.
	dirHandle, err := windows.CreateFile(dirPath, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(dirHandle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(dirHandle, &info); err != nil {
		return nil, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return nil, errors.New("service log path is not a regular directory")
	}
	if err := verifyServiceLogACL(dirHandle, serviceDirectoryACL); err != nil {
		return nil, err
	}

	name := filepath.Join(dir, "service.log")
	file, size, err := openServiceLogFile(name)
	if err != nil || size <= serviceLogLimit {
		return file, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	// Another service process may hold the file open without delete sharing.
	// If rotation is busy, continue to append to the verified current file.
	_ = os.Rename(name, name+".old")
	file, _, err = openServiceLogFile(name)
	return file, err
}

func openServiceLogFile(name string) (*os.File, uint64, error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, 0, err
	}
	attributes, err := windowsFileSecurity(serviceLogACL)
	if err != nil {
		return nil, 0, err
	}
	handle, err := windows.CreateFile(path, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES|windows.FILE_APPEND_DATA|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, attributes, windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, 0, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		windows.CloseHandle(handle)
		return nil, 0, err
	}
	if info.NumberOfLinks != 1 || info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		windows.CloseHandle(handle)
		return nil, 0, fmt.Errorf("refusing nonregular or multiply linked service log %q", name)
	}
	if err := verifyServiceLogACL(handle, serviceLogACL); err != nil {
		windows.CloseHandle(handle)
		return nil, 0, err
	}
	return os.NewFile(uintptr(handle), name), uint64(info.FileSizeHigh)<<32 | uint64(info.FileSizeLow), nil
}
