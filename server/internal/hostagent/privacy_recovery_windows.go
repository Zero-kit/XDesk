package hostagent

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"syscall"

	"golang.org/x/sys/windows"
)

func detachPrivacyRecovery(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

func lockPrivacyRecovery() (func(), error) {
	name := windows.StringToUTF16Ptr(`Local\XDeskPrivacyRecovery`)
	mutex, err := windows.CreateMutex(nil, false, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return nil, err
	}
	runtime.LockOSThread()
	release := func() {
		_ = windows.CloseHandle(mutex)
		runtime.UnlockOSThread()
	}
	r, err := windows.WaitForSingleObject(mutex, windows.INFINITE)
	if err != nil || (r != windows.WAIT_OBJECT_0 && r != windows.WAIT_ABANDONED) {
		release()
		return nil, fmt.Errorf("wait for privacy recovery mutex: result %d, error %v", r, err)
	}
	return func() {
		_ = windows.ReleaseMutex(mutex)
		release()
	}, nil
}

func restoreWindowsPrivacyAudio(id string) error {
	_, _, err := endpointMute(id, false)
	return err
}

func restorePrivacyDisplay(privacyUndo) error {
	return errors.New("Windows overlay is owned by the host process")
}
