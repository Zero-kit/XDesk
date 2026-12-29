package hostagent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestConcurrentRenameKeepsBothFiles(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("requires atomic no-replace rename")
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "dest")
	start := make(chan struct{})
	type result struct {
		source string
		err    error
	}
	results := make(chan result, 2)
	for _, name := range []string{"first", "second"} {
		source := filepath.Join(dir, name)
		if err := os.WriteFile(source, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		go func() {
			<-start
			results <- result{source: source, err: renameNoReplace(source, dest)}
		}()
	}
	close(start)
	succeeded := 0
	for range 2 {
		r := <-results
		switch {
		case r.err == nil:
			succeeded++
			if got, err := os.ReadFile(dest); err != nil || string(got) != filepath.Base(r.source) {
				t.Fatalf("winner was overwritten: %q, %v", got, err)
			}
		case errors.Is(r.err, os.ErrExist):
			if got, err := os.ReadFile(r.source); err != nil || string(got) != filepath.Base(r.source) {
				t.Fatalf("losing source was lost: %q, %v", got, err)
			}
		default:
			t.Fatal(r.err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("%d renames succeeded, want 1", succeeded)
	}
}

func TestTransferProbeDoesNotCreateDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	if offset := new(fileReceiver).probe("data.bin", dir, 10, fmt.Sprintf("%x", sha256.Sum256(nil))); offset != 0 {
		t.Fatalf("unexpected offset %d", offset)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("probe touched the directory: %v", err)
	}
}

func TestTransferClaimKeepsExistingFile(t *testing.T) {
	dir := t.TempDir()
	data := []byte("incoming")
	sha := fmt.Sprintf("%x", sha256.Sum256(data))
	var first, second fileReceiver
	defer first.close()
	defer second.close()
	if err := first.start("upload1", "data.bin", dir, int64(len(data)), 1, 0, sha); err != nil {
		t.Fatal(err)
	}
	if err := second.start("upload2", "data.bin", dir, int64(len(data)), 1, 0, sha); err == nil || err.Error() != "file_upload_busy" {
		t.Fatalf("second writer claimed the same partial file: %v", err)
	}
	existing := filepath.Join(dir, "data.bin")
	if err := os.WriteFile(existing, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	done, saved, err := first.addChunk("upload1", 0, data)
	if err != nil || !done || filepath.Base(saved) != "data (1).bin" {
		t.Fatalf("unexpected result: %v %q %v", done, saved, err)
	}
	for path, want := range map[string]string{existing: "existing", saved: "incoming"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("%s: %q, %v", path, got, err)
		}
	}
}

func TestTransferNameExhaustion(t *testing.T) {
	attempts := 0
	last := ""
	path, err := chooseDestPath(t.TempDir(), "data.bin", func(path string) error {
		attempts++
		last = filepath.Base(path)
		return os.ErrExist
	})
	if path != "" || !errors.Is(err, errTransferNamesExhausted) || attempts != 1000 || last != "data (999).bin" {
		t.Fatalf("unexpected fallback: %q, %v, %d, %s", path, err, attempts, last)
	}
}

type blockedPTYClose struct {
	ptyHandle
	release <-chan struct{}
}

func (p blockedPTYClose) Close() error {
	<-p.release
	return nil
}

func TestPTYInputOverflowDoesNotBlockControl(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	sess := &ptySession{handle: blockedPTYClose{release: release}, done: make(chan struct{}), input: make(chan []byte, 1)}
	sess.input <- []byte("queued")
	ps := &peerSession{rootCtx: context.Background(), ptys: map[string]*ptySession{"test": sess}}
	returned := make(chan struct{})
	go func() {
		new(Agent).handlePTYInput(ps, "test", "eA==")
		close(returned)
	}()
	select {
	case <-returned:
		select {
		case <-sess.done:
			if sess.closeError != "pty_input_overflow" {
				t.Fatal(sess.closeError)
			}
		default:
			t.Fatal("overflow left a partially delivered terminal command active")
		}
	case <-time.After(time.Second):
		t.Fatal("overflow blocked control")
	}
}

func TestTextInjectionQueueSerializesAndBoundsWork(t *testing.T) {
	var queue textInjectionQueue
	started := make(chan int, maxPendingTextJobs+1)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	queue.submit(func() { started <- 0; <-release })
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first text job did not start")
	}
	for i := 1; i <= maxPendingTextJobs; i++ {
		if !queue.submit(func() { started <- i }) {
			t.Fatalf("job %d was rejected", i)
		}
	}
	if queue.submit(func() {}) || len(started) != 0 {
		t.Fatal("queue overflow or overlapping injection")
	}
	close(release)
	for i := 1; i <= maxPendingTextJobs; i++ {
		select {
		case got := <-started:
			if got != i {
				t.Fatalf("job %d ran before %d", got, i)
			}
		case <-time.After(time.Second):
			t.Fatalf("job %d did not run", i)
		}
	}
}
