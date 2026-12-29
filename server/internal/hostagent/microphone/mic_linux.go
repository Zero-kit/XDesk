//go:build linux

package microphone

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// A private PulseAudio/PipeWire FIFO source is an input, never a sink.
// A server without module-pipe-source must decline this request.
type pipeMic struct {
	dir, module string
	fd          int
}

func openVirtualMic(parent context.Context) micDevice {
	if _, err := exec.LookPath("pactl"); err != nil {
		return nil
	}
	dir, err := os.MkdirTemp("", "xdesk-mic-")
	if err != nil {
		return nil
	}
	m := &pipeMic{dir: dir, fd: -1}
	name := filepath.Join(dir, "input")
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pactl", "load-module", "module-pipe-source",
		"source_name=xdesk_mic", "file="+name, "format=s16le", "rate=16000", "channels=1", "channel_map=mono").Output()
	id := strings.TrimSpace(string(out))
	if _, parseErr := strconv.ParseUint(id, 10, 32); err != nil || parseErr != nil {
		m.close()
		return nil
	}
	m.module = id
	for ctx.Err() == nil {
		if info, err := os.Lstat(name); err == nil && info.Mode()&os.ModeNamedPipe != 0 {
			fd, err := syscall.Open(name, syscall.O_WRONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
			if err == nil {
				m.fd = fd
				return m
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	m.close()
	return nil
}

func (m *pipeMic) write(data []byte) bool {
	// PulseAudio may stop draining while no application is recording.
	// Keep at most three packets and leave the writer nonblocking. A
	// permanent second reader would mask a disappeared virtual input.
	queued, err := unix.IoctlGetInt(m.fd, unix.TIOCINQ)
	if err != nil {
		return false
	}
	if queued >= 3*micPCMBytes {
		reader, err := unix.Open(filepath.Join(m.dir, "input"), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return false
		}
		var stale [3 * micPCMBytes]byte
		_, err = unix.Read(reader, stale[:])
		_ = unix.Close(reader)
		if err != nil && err != unix.EAGAIN {
			return false
		}
	}
	n, err := syscall.Write(m.fd, data)
	return err == syscall.EAGAIN || (err == nil && n == len(data))
}

func (m *pipeMic) close() {
	if m.fd >= 0 {
		_ = syscall.Close(m.fd)
	}
	if m.module != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, "pactl", "unload-module", m.module).Run()
	}
	_ = os.Remove(filepath.Join(m.dir, "input"))
	_ = os.Remove(m.dir)
}
