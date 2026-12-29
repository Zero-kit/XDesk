//go:build linux && uinputtest

package hostagent

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"
)

// In a disposable Linux VM with uinput loaded, run go test -tags uinputtest
// -run '^TestLinuxGamepadEvdevLoop$'. No physical input device is selected.
// Upload as a game through evdev and check the two replies on the wire.
func TestLinuxGamepadEvdevLoop(t *testing.T) {
	f, err := openUInputGamepad(true)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var name [64]byte
	const uiGetSysName64 = 0x8040552c
	if err := feedbackIOCTL(f)(uiGetSysName64, unsafe.Pointer(&name)); err != nil {
		t.Fatal(err)
	}
	sysname := string(bytes.TrimRight(name[:], "\x00"))
	if !validKernelName(sysname, "input") {
		t.Fatal("unexpected virtual device", sysname)
	}
	dir := filepath.Join("/sys/class/input", sysname)
	var game *os.File
	for range 100 {
		nodes, err := filepath.Glob(filepath.Join(dir, "event*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(nodes) == 1 {
			event := filepath.Base(nodes[0])
			if !validKernelName(event, "event") {
				t.Fatal("unexpected event node", event)
			}
			game, err = os.OpenFile(filepath.Join("/dev/input", event), os.O_RDWR, 0)
			if err == nil {
				break
			}
			if !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if game == nil {
		t.Fatal("no event node for the newly created virtual device")
	}
	defer game.Close()
	session := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 8)}
	var router padRouter
	router.slots[0].Store(&padBinding{peer: session, local: 2, device: &fakeHostPad{}})
	defer router.closeAll()
	pads := &linuxGamepads{rumble: router.rumble}
	pads.slots[0].file = f
	defer func() { pads.Lock(); pads.releaseLocked(0); pads.Unlock() }()
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		pads.readFeedback(0, f, feedbackIOCTL(f))
	}()
	const evSetFF = 0x40004580 | unsafe.Sizeof(ffEffect{})<<16
	e := testLinuxRumble(-1, 0x8800, 0x3300, 90, 20)
	if err := feedbackIOCTL(game)(evSetFF, unsafe.Pointer(&e)); err != nil {
		t.Fatal("upload", err)
	}
	if e.ID < 0 {
		t.Fatal("the kernel did not assign an effect ID")
	}
	start := time.Now()
	if err := emitUInputBatch(game, []linuxInputEvent{{Type: evFF, Code: uint16(e.ID), Value: 1}}); err != nil {
		t.Fatal("play", err)
	}
	for i, want := range [][2]uint8{{0x88, 0x33}, {0, 0}} {
		select {
		case pkt := <-session.relayCtrlCh:
			var reply struct {
				Type         string
				I            int
				Large, Small uint8
			}
			if len(pkt) < 2 || pkt[0] != 3 || json.Unmarshal(pkt[1:], &reply) != nil || reply.Type != "gp.rumble" || reply.I != 2 || [2]uint8{reply.Large, reply.Small} != want {
				t.Fatalf("bad response %q", pkt)
			}
			elapsed := time.Since(start)
			if elapsed < time.Duration(20+i*90)*time.Millisecond {
				t.Errorf("early transition %v", elapsed)
			}
			t.Logf("evdev effect %d to slot %d, motors %d/%d after %s", e.ID, reply.I, reply.Large, reply.Small, elapsed)
		case <-time.After(time.Second):
			t.Fatal("no motor update")
		}
	}
	const evRemoveFF = 0x40044581
	if err := ioctlInt(game.Fd(), evRemoveFF, uintptr(e.ID)); err != nil {
		t.Fatal("erase", err)
	}
	pads.Lock()
	pads.releaseLocked(0)
	pads.Unlock()
	select {
	case <-readerDone:
	case <-time.After(time.Second):
		t.Fatal("closing uinput did not wake its feedback reader")
	}
}
func validKernelName(s, prefix string) bool {
	if len(s) <= len(prefix) || s[:len(prefix)] != prefix {
		return false
	}
	for _, v := range s[len(prefix):] {
		if v < '0' || v > '9' {
			return false
		}
	}
	return true
}
