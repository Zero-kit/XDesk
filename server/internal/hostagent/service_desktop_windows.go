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
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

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

func syncInputDesktop() error {
	if !serviceWorkerMode.Load() {
		return nil
	}
	const maximumAllowed = 0x02000000
	const desktopAllAccess = 0x01FF
	hDesk, _, err1 := procOpenInputDesktop.Call(0, 0, maximumAllowed)
	if hDesk == 0 {
		hDesk, _, err1 = procOpenInputDesktop.Call(0, 0, desktopAllAccess)
	}
	if hDesk == 0 {
		log.Printf("[service] OpenInputDesktop failed: %v", err1)
		return fmt.Errorf("OpenInputDesktop: %w", err1)
	}
	defer procCloseDesktop.Call(hDesk)
	name := desktopNameOf(hDesk)
	r, _, err2 := procSetThreadDesktop.Call(hDesk)
	if r == 0 {
		log.Printf("[service] SetThreadDesktop(%s) failed: %v", name, err2)
		return fmt.Errorf("SetThreadDesktop(%s): %w", name, err2)
	}
	if prev, _ := lastLoggedDesktop.Load().(string); name != "" && prev != name {
		lastLoggedDesktop.Store(name)
		log.Printf("[service] switched thread desktop to %s", name)
	}
	return nil
}

// Existing input and overlay callers retain their best-effort behavior.
func withInputDesktop(fn func()) {
	if !serviceWorkerMode.Load() {
		fn()
		return
	}
	runOnInputDesktop(func(error) { fn() })
}

// Pin thread-local desktop and GDI state, and report attachment failures.
func runOnInputDesktop(fn func(error)) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	fn(syncInputDesktop())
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
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	app, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return nil, nil, nil, err
	}
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteWinArg(exe))
	for _, a := range args {
		parts = append(parts, quoteWinArg(a))
	}
	cmdLine, err := syscall.UTF16PtrFromString(strings.Join(parts, " "))
	if err != nil {
		return nil, nil, nil, err
	}
	deskUTF16, err := syscall.UTF16PtrFromString(`winsta0\` + desktop)
	if err != nil {
		return nil, nil, nil, err
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, nil, nil, err
	}
	defer attrs.Delete()

	var stdoutRead, stderrRead windows.Handle
	var handles [2]windows.Handle
	// Start with private pipes and make only the write ends inheritable.
	if err := windows.CreatePipe(&stdoutRead, &handles[0], nil, 0); err != nil {
		return nil, nil, nil, err
	}
	defer windows.CloseHandle(handles[0])
	stdoutR := os.NewFile(uintptr(stdoutRead), "desktop-child-stdout")
	started := false
	defer func() {
		if !started {
			_ = stdoutR.Close()
		}
	}()
	if err := windows.CreatePipe(&stderrRead, &handles[1], nil, 0); err != nil {
		return nil, nil, nil, err
	}
	defer windows.CloseHandle(handles[1])
	stderrR := os.NewFile(uintptr(stderrRead), "desktop-child-stderr")
	defer func() {
		if !started {
			_ = stderrR.Close()
		}
	}()
	for _, handle := range handles {
		if err := windows.SetHandleInformation(handle, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
			return nil, nil, nil, err
		}
	}
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), unsafe.Sizeof(handles)); err != nil {
		return nil, nil, nil, err
	}

	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Desktop = deskUTF16
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdOutput, si.StdErr = handles[0], handles[1]
	si.ProcThreadAttributeList = attrs.List()

	var pi windows.ProcessInformation
	const createNoWindow = 0x08000000
	if err := windows.CreateProcess(app, cmdLine, nil, nil, true, createNoWindow|windows.EXTENDED_STARTUPINFO_PRESENT, nil, nil, &si.StartupInfo, &pi); err != nil {
		return nil, nil, nil, err
	}
	started = true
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
