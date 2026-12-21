package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestHostOwnership(t *testing.T) {
	if path := os.Getenv("XDESK_TEST_OWNER_PATH"); path != "" {
		release, err := lockHost(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		fmt.Println("locked")
		_, _ = os.Stdin.Read(make([]byte, 1))
		return
	}
	for _, force := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "host.lock")
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHostOwnership$")
		cmd.Env = append(os.Environ(), "XDESK_TEST_OWNER_PATH="+path)
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		output, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "locked\n" {
			t.Fatalf("owner failed %q %v", line, err)
		}
		busy, stop := context.WithTimeout(ctx, 150*time.Millisecond)
		if unlock, err := lockHost(busy, path); !errors.Is(err, context.DeadlineExceeded) {
			if unlock != nil {
				unlock()
			}
			t.Fatalf("concurrent owner: %v", err)
		}
		stop()
		if force {
			if err := cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
		} else {
			input.Close()
		}
		next, err := lockHost(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if err = cmd.Wait(); (err != nil) != force {
			t.Fatalf("force=%v wait=%v", force, err)
		}
		next()
		cancel()
	}
}
