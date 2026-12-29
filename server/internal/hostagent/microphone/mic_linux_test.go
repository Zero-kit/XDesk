package microphone

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMicPipeIdleReader(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "input")
	if err := unix.Mkfifo(name, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := unix.Open(name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	w, err := unix.Open(name, unix.O_WRONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		unix.Close(r)
		t.Fatal(err)
	}
	m := pipeMic{dir: dir, fd: w}
	defer unix.Close(w)
	var frame [micPCMBytes]byte
	for i := 0; i < 250; i++ {
		frame[0] = byte(i)
		if !m.write(frame[:]) {
			t.Fatalf("idle reader disconnected at frame %d", i)
		}
	}
	n, err := unix.Read(r, frame[:])
	unix.Close(r)
	if err != nil || n != len(frame) || frame[0] < 247 {
		t.Fatalf("stale audio: %d %d %v", n, frame[0], err)
	}
	if m.write(frame[:]) {
		t.Fatal("writer accepted after source disappeared")
	}
}
