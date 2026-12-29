//go:build windows

package winservice

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/hostagent/hostlang"
)

// Hold an exclusive handle while changing the SCM command and its credential.
// Windows releases the handle if the installer or sync command exits.
func lockServiceConfiguration() (func(), error) {
	dir, dirHandle, err := openServiceDirectory(serviceCredentialsDirectory)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(dirHandle)
	path := windows.StringToUTF16Ptr(filepath.Join(dir, "configuration.lock"))
	attrs, err := windowsFileSecurity(serviceLogACL)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ|windows.READ_CONTROL,
		0, attrs, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil, errors.New(hostlang.Text("系统服务正在更新，请稍后重试", "Service configuration is changing. Try again shortly"))
	}
	if err != nil {
		return nil, err
	}
	if err := verifyServiceCredentialFile(handle); err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	return func() { _ = windows.CloseHandle(handle) }, nil
}

const (
	serviceCredentialsDirectory = "XDesk-Service-Credentials"
	serviceCredentialMaxBytes   = 16 << 10
	serviceCredentialFileLimit  = 32 << 10
	serviceCredentialMagic      = "XDesk-DPAPI\x00"
	serviceCredentialV1         = serviceCredentialMagic + "\x01"
)

func serviceCredentialName(dir, ref string) (string, error) {
	if _, err := hex.DecodeString(ref); len(ref) != 32 || err != nil {
		return "", errors.New("invalid service credential reference")
	}
	return filepath.Join(dir, ref+".token"), nil
}

func verifyServiceCredentialFile(handle windows.Handle) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.NumberOfLinks != 1 || info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		return errors.New("invalid service credential file")
	}
	return verifyServiceLogACL(handle, serviceLogACL)
}

func sealServiceCredential(token string) ([]byte, error) {
	if len(token) == 0 || len(token) > serviceCredentialMaxBytes {
		return nil, errors.New("invalid service credential length")
	}
	raw := []byte(token)
	defer clear(raw)
	input := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var output windows.DataBlob
	flags := uint32(windows.CRYPTPROTECT_LOCAL_MACHINE | windows.CRYPTPROTECT_UI_FORBIDDEN)
	if err := windows.CryptProtectData(&input, nil, nil, 0, nil, flags, &output); err != nil {
		return nil, err
	}
	if output.Data == nil {
		return nil, errors.New("empty protected service credential")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	if output.Size == 0 || output.Size > uint32(serviceCredentialFileLimit-len(serviceCredentialV1)) {
		return nil, errors.New("invalid protected service credential length")
	}
	return append([]byte(serviceCredentialV1), unsafe.Slice(output.Data, int(output.Size))...), nil
}

// The legacy flag allows a service repair or sync to replace its old reference
// transactionally. Startup can continue reading an existing ACL-verified file.
func decodeServiceCredential(data []byte) (token string, legacy bool, err error) {
	if len(data) == 0 || len(data) > serviceCredentialFileLimit {
		return "", false, errors.New("invalid service credential length")
	}
	if !bytes.HasPrefix(data, []byte(serviceCredentialMagic)) {
		// Pre-pairing installations stored exactly one token. A paired
		// credential is accepted only inside the protected format.
		if len(data) > serviceCredentialMaxBytes || bytes.IndexAny(data, "\x00\r\n") >= 0 {
			return "", false, errors.New("invalid legacy service credential")
		}
		return string(data), true, nil
	}
	protected, ok := bytes.CutPrefix(data, []byte(serviceCredentialV1))
	if !ok || len(protected) == 0 {
		return "", false, errors.New("invalid protected service credential format")
	}
	input := windows.DataBlob{Size: uint32(len(protected)), Data: &protected[0]}
	var output windows.DataBlob
	if err := windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output); err != nil {
		return "", false, err
	}
	if output.Data == nil {
		return "", false, errors.New("empty decrypted service credential")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	raw := unsafe.Slice(output.Data, int(output.Size))
	defer clear(raw)
	if len(raw) == 0 || len(raw) > serviceCredentialMaxBytes {
		return "", false, errors.New("invalid decrypted service credential length")
	}
	return string(raw), false, nil
}

func createServiceCredential(token string) (string, error) {
	protected, err := sealServiceCredential(token)
	if err != nil {
		return "", err
	}
	dir, handle, err := openServiceDirectory(serviceCredentialsDirectory)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(handle)
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return "", err
	}
	ref := hex.EncodeToString(nonce[:])
	name, _ := serviceCredentialName(dir, ref)
	path := windows.StringToUTF16Ptr(name)
	attrs, err := windowsFileSecurity(serviceLogACL)
	if err != nil {
		return "", err
	}
	fileHandle, err := windows.CreateFile(path, windows.GENERIC_WRITE|windows.READ_CONTROL, 0, attrs,
		windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", err
	}
	file := os.NewFile(uintptr(fileHandle), name)
	if err = verifyServiceCredentialFile(fileHandle); err == nil {
		_, err = file.Write(protected)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return ref, nil
}

func ReadCredential(ref string) (string, error) {
	token, _, err := readServiceCredential(ref)
	return token, err
}

func readServiceCredential(ref string) (string, bool, error) {
	dir, handle, err := openServiceDirectory(serviceCredentialsDirectory)
	if err != nil {
		return "", false, err
	}
	defer windows.CloseHandle(handle)
	name, err := serviceCredentialName(dir, ref)
	if err != nil {
		return "", false, err
	}
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(name), windows.GENERIC_READ|windows.READ_CONTROL,
		windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", false, err
	}
	file := os.NewFile(uintptr(h), name)
	defer file.Close()
	if err = verifyServiceCredentialFile(h); err != nil {
		return "", false, err
	}
	data, err := io.ReadAll(io.LimitReader(file, serviceCredentialFileLimit+1))
	if err != nil {
		return "", false, err
	}
	defer clear(data)
	return decodeServiceCredential(data)
}

func removeServiceCredential(ref string) {
	if ref == "" {
		return
	}
	dir, handle, err := openServiceDirectory(serviceCredentialsDirectory)
	if err != nil {
		return
	}
	defer windows.CloseHandle(handle)
	if name, err := serviceCredentialName(dir, ref); err == nil {
		_ = os.Remove(name)
	}
}
