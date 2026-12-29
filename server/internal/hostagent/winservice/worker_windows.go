//go:build windows

package winservice

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const serviceStopEventPrefix = `Global\XDesk.WorkerStop.`

type serviceWorkerProcess struct {
	process windows.Handle
	stop    windows.Handle
}

func (child *serviceWorkerProcess) shutdown() {
	if child.process == 0 {
		return
	}
	defer func() {
		_ = windows.CloseHandle(child.stop)
		_ = windows.CloseHandle(child.process)
		*child = serviceWorkerProcess{}
	}()
	if result, _ := windows.WaitForSingleObject(child.process, 0); result == windows.WAIT_OBJECT_0 {
		return
	}
	if err := windows.SetEvent(child.stop); err == nil {
		if result, err := windows.WaitForSingleObject(child.process, 5000); err == nil && result == windows.WAIT_OBJECT_0 {
			return
		}
	} else {
		log.Printf("[service] could not signal worker shutdown: %v", err)
	}
	log.Printf("[service] worker shutdown deadline exceeded")
	_ = windows.TerminateProcess(child.process, 1)
	_, _ = windows.WaitForSingleObject(child.process, 1000)
}

func createServiceWorkerEvent() (windows.Handle, string, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return 0, "", err
	}
	name := serviceStopEventPrefix + hex.EncodeToString(nonce[:])
	security, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)")
	if err != nil {
		return 0, "", err
	}
	attributes := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: security}
	handle, err := windows.CreateEvent(&attributes, 1, 0, windows.StringToUTF16Ptr(name))
	if err != nil {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		return 0, "", err
	}
	return handle, name, nil
}

func spawnWorkerInSession(sessionID uint32, exePath string, workerArgs []string) (serviceWorkerProcess, error) {
	var curTok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_ADJUST_SESSIONID, &curTok); err != nil {
		return serviceWorkerProcess{}, err
	}
	defer curTok.Close()

	var dupTok windows.Token
	if err := windows.DuplicateTokenEx(curTok, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &dupTok); err != nil {
		return serviceWorkerProcess{}, err
	}
	defer dupTok.Close()

	if err := windows.SetTokenInformation(dupTok, windows.TokenSessionId, (*byte)(unsafe.Pointer(&sessionID)), uint32(unsafe.Sizeof(sessionID))); err != nil {
		return serviceWorkerProcess{}, err
	}

	stop, eventName, err := createServiceWorkerEvent()
	if err != nil {
		return serviceWorkerProcess{}, err
	}
	started := false
	defer func() {
		if !started {
			_ = windows.CloseHandle(stop)
		}
	}()
	parts := make([]string, 0, len(workerArgs)+4)
	parts = append(parts, quoteWinArg(exePath), "-service-worker", "-service-stop-event", quoteWinArg(eventName))
	for _, a := range workerArgs {
		parts = append(parts, quoteWinArg(a))
	}
	cmdLine, err := syscall.UTF16PtrFromString(strings.Join(parts, " "))
	if err != nil {
		return serviceWorkerProcess{}, err
	}
	desktop, _ := syscall.UTF16PtrFromString(`winsta0\default`)

	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Desktop = desktop
	var pi windows.ProcessInformation

	const createNoWindow = 0x08000000
	r, _, callErr := procCreateProcessAsUserW.Call(
		uintptr(dupTok),
		0,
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
		return serviceWorkerProcess{}, callErr
	}
	_ = windows.CloseHandle(pi.Thread)
	started = true
	return serviceWorkerProcess{process: pi.Process, stop: stop}, nil
}

// The SCM can terminate the service without delivering Stop. Hold a process
// handle (not a PID poll) so an orphan worker cannot keep a software device.
func WatchParent(stop func(), eventName string) error {
	pid := os.Getppid()
	if pid <= 0 {
		return fmt.Errorf("service parent missing")
	}
	parent, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return err
	}
	var created, self, exit, kernel, user windows.Filetime
	if err = windows.GetProcessTimes(parent, &created, &exit, &kernel, &user); err == nil {
		err = windows.GetProcessTimes(windows.CurrentProcess(), &self, &exit, &kernel, &user)
	}
	if err != nil || created.Nanoseconds() > self.Nanoseconds() {
		windows.CloseHandle(parent)
		return fmt.Errorf("cannot verify service parent %d", pid)
	}
	handles := []windows.Handle{parent}
	if eventName != "" {
		nonce, ok := strings.CutPrefix(eventName, serviceStopEventPrefix)
		if _, err := hex.DecodeString(nonce); !ok || len(nonce) != 32 || err != nil {
			_ = windows.CloseHandle(parent)
			return fmt.Errorf("invalid service worker stop event")
		}
		event, err := windows.OpenEvent(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(eventName))
		if err != nil {
			_ = windows.CloseHandle(parent)
			return err
		}
		handles = append(handles, event)
	}
	go func() {
		_, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		for _, handle := range handles {
			_ = windows.CloseHandle(handle)
		}
		if err != nil {
			log.Printf("[service] worker shutdown wait failed: %v", err)
		}
		stop()
		// A hung driver or capture shutdown must not keep the worker alive.
		time.Sleep(8 * time.Second)
		os.Exit(1)
	}()
	return nil
}
