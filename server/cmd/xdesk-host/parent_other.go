//go:build !windows

package main

import (
	"context"
	"os"
	"time"
)

func watchParent(ctx context.Context, pid int, stop context.CancelFunc) error {
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for os.Getppid() == pid {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
		stop()
	}()
	return nil
}
