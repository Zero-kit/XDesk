//go:build windows

package hostagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procCreatePseudoConsole       = kernel32Svc.NewProc("CreatePseudoConsole")
	procResizePseudoConsole       = kernel32Svc.NewProc("ResizePseudoConsole")
	procClosePseudoConsole        = kernel32Svc.NewProc("ClosePseudoConsole")
	procUpdateProcThreadAttribute = kernel32Svc.NewProc("UpdateProcThreadAttribute")
	procCreateRestrictedToken     = advapi32Svc.NewProc("CreateRestrictedToken")
)

const (
	procThreadAttributeJobList       = 0x0002000d
	procThreadAttributePseudoConsole = 0x00020016
	extendedStartupInfoPresent       = 0x00080000
	disableMaxPrivilege              = 0x1
)

type winConPTY struct {
	hpc     windows.Handle
	inWrite *os.File
	outRead *os.File
	process windows.Handle
	job     windows.Handle
	done    chan struct{}
	shell   string
	mu      sync.Mutex
	closed  bool

	exitCode int
}

func packCoord(cols, rows int) uintptr {
	return uintptr(uint32(uint16(rows))<<16 | uint32(uint16(cols)))
}

// A service must never pass its own token or environment to an interactive shell.
func shellUserToken() (windows.Token, error) {
	var token windows.Token
	service := serviceWorkerMode.Load()
	if service {
		sid, _, _ := procWTSGetActiveConsole.Call()
		if uint32(sid) == 0xffffffff {
			return 0, errors.New("no_console_user")
		}
		if err := windows.WTSQueryUserToken(uint32(sid), &token); err != nil {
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

func startLocalPTY(cols, rows int) (ptyHandle, error) {
	if procCreatePseudoConsole.Find() != nil {
		return nil, errors.New("conpty_required")
	}

	token, err := shellUserToken()
	if err != nil {
		return nil, err
	}
	defer token.Close()
	workDir, err := token.GetUserProfileDirectory()
	if err != nil {
		return nil, err
	}
	workDirPtr, err := syscall.UTF16PtrFromString(workDir)
	if err != nil {
		return nil, err
	}
	var env *uint16
	if err = windows.CreateEnvironmentBlock(&env, token, false); err != nil {
		return nil, err
	}
	defer windows.DestroyEnvironmentBlock(env)
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	shellPath := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	if _, err := os.Stat(shellPath); err != nil {
		shellPath = filepath.Join(system, "cmd.exe")
	}
	app, err := syscall.UTF16PtrFromString(shellPath)
	if err != nil {
		return nil, err
	}
	cmdLine, err := syscall.UTF16PtrFromString(quoteWinArg(shellPath))
	if err != nil {
		return nil, err
	}

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("create terminal job: %w", err)
	}
	jobAttached := false
	defer func() {
		if !jobAttached {
			_ = windows.CloseHandle(job)
		}
	}()
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, fmt.Errorf("configure terminal job: %w", err)
	}

	var inRead, inWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("CreatePipe in: %w", err)
	}
	var outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		_ = windows.CloseHandle(inRead)
		_ = windows.CloseHandle(inWrite)
		return nil, fmt.Errorf("CreatePipe out: %w", err)
	}

	var hpc windows.Handle
	hr, _, _ := procCreatePseudoConsole.Call(
		packCoord(cols, rows),
		uintptr(inRead),
		uintptr(outWrite),
		0,
		uintptr(unsafe.Pointer(&hpc)),
	)
	// ConPTY duplicates the pipe ends it needs; close our copies of the child-facing ends.
	_ = windows.CloseHandle(inRead)
	_ = windows.CloseHandle(outWrite)
	if hr != 0 {
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("CreatePseudoConsole failed: 0x%x", hr)
	}

	defer func() {
		if !jobAttached {
			_ = windows.CloseHandle(inWrite)
			_ = windows.CloseHandle(outRead)
			procClosePseudoConsole.Call(uintptr(hpc))
		}
	}()
	// Windows retains the job-list pointer until process creation is complete.
	var pinned runtime.Pinner
	pinned.Pin(&job)
	defer pinned.Unpin()
	attributes, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return nil, fmt.Errorf("allocate terminal startup attributes: %w", err)
	}
	defer attributes.Delete()

	r, _, callErr := procUpdateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(attributes.List())),
		0,
		procThreadAttributePseudoConsole,
		uintptr(hpc),
		unsafe.Sizeof(hpc),
		0,
		0,
	)
	if r == 0 {
		return nil, fmt.Errorf("UpdateProcThreadAttribute: %w", callErr)
	}
	if err := attributes.Update(procThreadAttributeJobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return nil, fmt.Errorf("attach terminal job: %w", err)
	}

	var siEx windows.StartupInfoEx
	siEx.Cb = uint32(unsafe.Sizeof(siEx))
	siEx.ProcThreadAttributeList = attributes.List()

	var pi windows.ProcessInformation
	err = windows.CreateProcessAsUser(
		token, app,
		cmdLine,
		nil,
		nil,
		false,
		extendedStartupInfoPresent|windows.CREATE_UNICODE_ENVIRONMENT,
		env,
		workDirPtr,
		&siEx.StartupInfo,
		&pi,
	)
	if err != nil {
		return nil, fmt.Errorf("CreateProcess(%s): %w", shellPath, err)
	}

	jobAttached = true
	_ = windows.CloseHandle(pi.Thread)
	p := &winConPTY{
		hpc:     hpc,
		inWrite: os.NewFile(uintptr(inWrite), "conpty-in"),
		outRead: os.NewFile(uintptr(outRead), "conpty-out"),
		process: pi.Process,
		job:     job,
		done:    make(chan struct{}),
		shell:   shellPath,
	}
	go p.reap()
	return p, nil
}

func (p *winConPTY) Read(b []byte) (int, error) {
	return p.outRead.Read(b)
}

func (p *winConPTY) Write(b []byte) (int, error) {
	return p.inWrite.Write(b)
}

func (p *winConPTY) Resize(cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("pty closed")
	}
	hr, _, _ := procResizePseudoConsole.Call(uintptr(p.hpc), packCoord(cols, rows))
	if hr != 0 {
		return fmt.Errorf("ResizePseudoConsole: 0x%x", hr)
	}
	return nil
}

func (p *winConPTY) Shell() string {
	return p.shell
}

// One waiter owns both process and console handles. The output reader stays
// alive while ClosePseudoConsole drains the final bytes of a normal exit.
func (p *winConPTY) reap() {
	defer close(p.done)
	_, _ = windows.WaitForSingleObject(p.process, windows.INFINITE)
	var code uint32
	p.exitCode = -1
	if windows.GetExitCodeProcess(p.process, &code) == nil {
		p.exitCode = int(code)
	}
	p.mu.Lock()
	p.closed = true
	p.closeJobLocked()
	_ = windows.CloseHandle(p.process)
	p.mu.Unlock()
	procClosePseudoConsole.Call(uintptr(p.hpc))
	_ = p.inWrite.Close()
}

func (p *winConPTY) Wait() int { <-p.done; return p.exitCode }

func (p *winConPTY) closeJobLocked() {
	if p.job != 0 {
		_ = windows.CloseHandle(p.job)
		p.job = 0
	}
}

func (p *winConPTY) Close() error {
	p.mu.Lock()
	p.closed = true
	p.closeJobLocked()
	p.mu.Unlock()
	_ = p.outRead.Close()
	_ = p.inWrite.Close()
	return nil
}
