//go:build darwin || linux

package hostagent

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

type unixPTY struct {
	master   *os.File
	cmd      *exec.Cmd
	shell    string
	mu       sync.Mutex
	closed   bool
	waitOnce sync.Once
	exitCode int
	exited   bool
}

func openUnixPTY() (*os.File, *os.File, error) {
	masterFD, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}
	master := os.NewFile(uintptr(masterFD), "/dev/ptmx")

	slaveName, err := unlockAndNameSlave(masterFD)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	slaveFD, err := unix.Open(slaveName, unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("open slave %s: %w", slaveName, err)
	}
	slave := os.NewFile(uintptr(slaveFD), slaveName)
	return master, slave, nil
}

func resolveUnixShell() (string, []string) {
	candidates := []string{
		strings.TrimSpace(os.Getenv("SHELL")),
		"/bin/zsh",
		"/bin/bash",
		"/bin/sh",
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			if strings.HasSuffix(c, "/zsh") || strings.HasSuffix(c, "/bash") {
				return c, []string{"-l"}
			}
			return c, nil
		}
	}
	return "/bin/sh", nil
}

func startLocalPTY(cols, rows int) (ptyHandle, error) {
	master, slave, err := openUnixPTY()
	if err != nil {
		return nil, err
	}
	if err := setUnixWinsize(master, cols, rows); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, fmt.Errorf("set terminal size: %w", err)
	}

	shellPath, args := resolveUnixShell()
	cmd := exec.Command(shellPath, args...)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cmd.Dir = home
	}
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "XDESK_") {
			env = append(env, kv)
		}
	}
	hasTerm := false
	hasColorTerm := false
	for i, kv := range env {
		if strings.HasPrefix(kv, "TERM=") {
			env[i] = "TERM=xterm-256color"
			hasTerm = true
		} else if strings.HasPrefix(kv, "COLORTERM=") {
			env[i] = "COLORTERM=truecolor"
			hasColorTerm = true
		}
	}
	if !hasTerm {
		env = append(env, "TERM=xterm-256color")
	}
	if !hasColorTerm {
		env = append(env, "COLORTERM=truecolor")
	}
	cmd.Env = env
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}

	if err := cmd.Start(); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, fmt.Errorf("start shell %s: %w", shellPath, err)
	}
	// Parent does not need the slave FD once child inherits it.
	_ = slave.Close()

	return &unixPTY{
		master: master,
		cmd:    cmd,
		shell:  shellPath,
	}, nil
}

func setUnixWinsize(master *os.File, cols, rows int) error {
	conn, err := master.SyscallConn()
	if err != nil {
		return err
	}
	ws := &unix.Winsize{
		Row: uint16(rows),
		Col: uint16(cols),
	}
	var ioctlErr error
	if err := conn.Control(func(fd uintptr) {
		ioctlErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, ws)
	}); err != nil {
		return err
	}
	return ioctlErr
}

func (p *unixPTY) Read(b []byte) (int, error) {
	return p.master.Read(b)
}

func (p *unixPTY) Write(b []byte) (int, error) {
	return p.master.Write(b)
}

func (p *unixPTY) Resize(cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("pty closed")
	}
	return setUnixWinsize(p.master, cols, rows)
}

func (p *unixPTY) Shell() string {
	return p.shell
}

func (p *unixPTY) Wait() int {
	p.waitOnce.Do(func() {
		if p.cmd == nil {
			return
		}
		err := p.cmd.Wait()
		p.mu.Lock()
		p.exited = true
		p.mu.Unlock()
		if err == nil {
			p.exitCode = 0
			return
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			p.exitCode = exitErr.ExitCode()
		} else {
			p.exitCode = -1
		}
	})
	return p.exitCode
}

func (p *unixPTY) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	exited := p.exited
	p.mu.Unlock()

	if !exited && p.cmd != nil && p.cmd.Process != nil {
		_ = unix.Kill(-p.cmd.Process.Pid, unix.SIGHUP)
		_ = unix.Kill(-p.cmd.Process.Pid, unix.SIGKILL)
	}
	return p.master.Close()
}
