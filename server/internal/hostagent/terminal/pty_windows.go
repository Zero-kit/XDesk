//go:build windows

package terminal

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"xdesk/server/internal/hostagent/consoleuser"

	"golang.org/x/sys/windows"
)

var (
	procCreatePseudoConsole       = kernel32Svc.NewProc("CreatePseudoConsole")
	procUpdateProcThreadAttribute = kernel32Svc.NewProc("UpdateProcThreadAttribute")
	kernel32Svc                   = windows.NewLazySystemDLL("kernel32.dll")
)

const (
	procThreadAttributeJobList       = 0x0002000d
	procThreadAttributePseudoConsole = 0x00020016
	extendedStartupInfoPresent       = 0x00080000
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

func consoleSize(cols, rows int) windows.Coord {
	return windows.Coord{X: int16(cols), Y: int16(rows)}
}

func startLocalPTY(cols, rows int, service bool) (ptyHandle, error) {
	if procCreatePseudoConsole.Find() != nil {
		return nil, errors.New("conpty_required")
	}

	token, err := consoleuser.Token(service)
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
	cmdLine, err := syscall.UTF16PtrFromString(syscall.EscapeArg(shellPath))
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
	err = windows.CreatePseudoConsole(consoleSize(cols, rows), inRead, outWrite, 0, &hpc)
	// ConPTY duplicates the pipe ends it needs; close our copies of the child-facing ends.
	_ = windows.CloseHandle(inRead)
	_ = windows.CloseHandle(outWrite)
	if err != nil {
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("CreatePseudoConsole: %w", err)
	}

	defer func() {
		if !jobAttached {
			_ = windows.CloseHandle(inWrite)
			_ = windows.CloseHandle(outRead)
			windows.ClosePseudoConsole(hpc)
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
	return windows.ResizePseudoConsole(p.hpc, consoleSize(cols, rows))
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
	windows.ClosePseudoConsole(p.hpc)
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
