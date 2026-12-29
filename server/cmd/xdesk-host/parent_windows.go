//go:build windows

package main

import (
	"context"
	"errors"
	"log"
	"math"

	"golang.org/x/sys/windows"
)

func watchParent(ctx context.Context, pid int, stop context.CancelFunc) error {
	if pid <= 0 || uint64(pid) > math.MaxUint32 {
		return errors.New("invalid parent PID")
	}
	parent, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return err
	}
	var parentCreated, selfCreated, exit, kernel, user windows.Filetime
	err = windows.GetProcessTimes(parent, &parentCreated, &exit, &kernel, &user)
	if err == nil {
		err = windows.GetProcessTimes(windows.CurrentProcess(), &selfCreated, &exit, &kernel, &user)
	}
	if err == nil && parentCreated.Nanoseconds() > selfCreated.Nanoseconds() {
		err = errors.New("parent PID was reused")
	}
	if err != nil {
		_ = windows.CloseHandle(parent)
		return err
	}
	exitEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(parent)
		return err
	}
	wakeDone := make(chan struct{})
	stopWake := context.AfterFunc(ctx, func() {
		defer close(wakeDone)
		if err := windows.SetEvent(exitEvent); err != nil {
			log.Printf("[host] parent cancellation wake failed: %v", err)
		}
	})
	go func() {
		defer windows.CloseHandle(parent)
		defer func() {
			// If cancellation started, let SetEvent finish before closing
			// the handle. Windows may reuse its value immediately.
			if !stopWake() {
				<-wakeDone
			}
			_ = windows.CloseHandle(exitEvent)
		}()
		status, err := windows.WaitForMultipleObjects([]windows.Handle{exitEvent, parent}, false, windows.INFINITE)
		if err != nil {
			log.Printf("[host] parent wait failed: %v", err)
		}
		if status != windows.WAIT_OBJECT_0 || err != nil {
			stop()
		}
	}()
	return nil
}
