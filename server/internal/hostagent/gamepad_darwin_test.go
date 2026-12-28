//go:build darwin && cgo

package hostagent

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime/cgo"
	"sync"
	"testing"
	"time"

	"xdesk/server/internal/stream"
)

func TestMacHIDGamepadReport(t *testing.T) {
	neutral := macHIDReport(stream.GamepadState{})
	if neutral != [13]byte{2: 8} {
		t.Fatal("not neutral", neutral)
	}
	for d, hat := range map[uint16]byte{1: 0, 9: 1, 8: 2, 10: 3, 2: 4, 6: 5, 4: 6, 5: 7, 3: 8, 12: 8} {
		b := macHIDReport(stream.GamepadState{Buttons: 0xf7f0 | d, LX: -32768, LY: -32768, RX: 157, RY: 32767, LT: 19, RT: 251})
		if b[0] != 255 || b[1] != 7 || b[2] != hat || b[11] != 19 || b[12] != 251 {
			t.Fatalf("buttons %x", b)
		}
		for i, want := range []int16{-32768, 32767, 157, -32767} {
			if got := int16(binary.LittleEndian.Uint16(b[3+2*i:])); got != want {
				t.Errorf("axis %d=%d wanted %d", i, got, want)
			}
		}
	}
	// Verify the actual data widths and haptic usages in the descriptor.
	width, count, page, usage, depth := 0, 0, 0, 0, 0
	var input, output, feature, controllers int
	for i := 0; i < len(padHIDDescriptor); {
		code := padHIDDescriptor[i]
		n := []int{0, 1, 2, 4}[code&3]
		i++
		switch code {
		case 0x05:
			page = int(padHIDDescriptor[i])
		case 0x09:
			usage = int(padHIDDescriptor[i])
		case 0xa1:
			if page == 0x0e && usage == 1 && depth == 1 && padHIDDescriptor[i] == 2 {
				controllers++
			}
			depth++
		case 0xc0:
			depth--
		case 0x75:
			width = int(padHIDDescriptor[i])
		case 0x95:
			count = int(padHIDDescriptor[i])
		case 0x85:
			t.Fatal("expected unnumbered reports")
		case 0x81:
			input += width * count
		case 0x91:
			if page != 0x0e || depth != 2 || usage != []int{0x21, 0x23}[(output/8)%2] {
				t.Fatal("invalid trigger/intensity")
			}
			output += width * count
		case 0xb1:
			if !(page == 0x0a && usage == 3 && depth == 3 || page == 0x0e && usage == 0x28 && depth == 2) {
				t.Fatal("invalid waveform/cutoff")
			}
			feature += width * count
		}
		i += n
	}
	if input != 8*len(neutral) || output != 8*macOutputSize || feature != 8*macFeatureSize || controllers != 2 || depth != 0 {
		t.Fatalf("input=%d output=%d feature=%d controllers=%d depth=%d", input, output, feature, controllers, depth)
	}
}

func TestMacMappingExplicitAndIsolated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		body    string
		enabled bool
	}{{"{}", false}, {"{", false}, {"{\"mac_gamepad_mapping\":true}", true}} {
		if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		if macGamepadMapping(path) != tc.enabled {
			t.Fatal("unexpected mapping choice", tc)
		}
	}
	ps := &peerSession{rootCtx: t.Context()}
	var events []heldControl
	h := &heldInputs{send: func(c heldControl, _ bool) { events = append(events, c) }}
	moved := make(chan [2]int, 1)
	pad := newMappedPad(ps, h, func(dx, dy int) {
		select {
		case moved <- [2]int{dx, dy}:
		default:
		}
	})
	defer pad.close()
	h.set(ps, heldControl{vk: 'W'}, true)
	pad.write(stream.GamepadState{LY: 30000, RX: 32767, RT: 255, Buttons: 0x1000})
	select {
	case delta := <-moved:
		if delta[0] <= 0 || delta[1] != 0 {
			t.Fatal(delta)
		}
	case <-time.After(time.Second):
		t.Fatal("no held-stick movement")
	}
	pad.write(stream.GamepadState{LY: 11000})
	if pad.stop != nil || pad.down != 1<<16 || len(events) != 5 {
		t.Fatal("trigger or A release, movement hysteresis", pad.down, events)
	}
	pad.close()
	if len(events) != 5 {
		t.Fatal("released a keyboard-owned key")
	}
	h.release(ps)
	if len(events) != 6 || events[5].vk != 'W' {
		t.Fatal(events)
	}
}

// Feed simulated reports into the actual protocol and router, never create
// virtual devices or require a signed host for these tests.
func TestMacHIDGamepadHaptics(t *testing.T) {
	router := &padRouter{}
	ps := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 32)}
	p := newMacHIDPad(router, 2)
	router.slots[2].Store(&padBinding{device: p, local: 1, peer: ps})
	defer router.closeAll()
	var feature [macFeatureSize]byte
	if !p.feature(&feature) || feature != [macFeatureSize]byte{5, 16, 0, 0, 2, 5, 16, 0, 0, 2} {
		t.Fatal("invalid rumble feature", feature)
	}
	// Attempted writes to list entries are ignored. Only cutoff is writable.
	feature[0], feature[4], feature[9] = 0, 1, 3
	if !p.setReport(true, feature[:]) || !p.feature(&feature) || feature != [macFeatureSize]byte{5, 16, 0, 0, 1, 5, 16, 0, 0, 3} {
		t.Fatal("feature roundtrip", feature)
	}
	if p.setReport(true, feature[:9]) || p.setReport(false, []byte{3, 100, 3}) || p.setReport(false, []byte{3, 100, 3, 101}) || p.setReport(false, []byte{3, 100, 4, 0}) {
		t.Fatal("accepted a malformed report")
	}
	feature[9] = 11
	if p.setReport(true, feature[:]) || p.timer != nil || p.last != [2]byte{} {
		t.Fatal("invalid command changed state")
	}
	expect := func(large, small int) {
		t.Helper()
		select {
		case raw := <-ps.relayCtrlCh:
			var msg struct {
				Type            string
				I, Large, Small int
			}
			if len(raw) == 0 || raw[0] != 3 || json.Unmarshal(raw[1:], &msg) != nil || msg.Type != "gp.rumble" || msg.I != 1 || msg.Large != large || msg.Small != small {
				t.Fatalf("wrong peer, slot or motor: %q", raw)
			}
		case <-time.After(time.Second):
			t.Fatal("no rumble delivered")
		}
	}
	if !p.setReport(false, []byte{3, 100, 3, 50}) {
		t.Fatal("play")
	}
	expect(255, 128)
	p.setReport(false, []byte{2, 0, 1, 0})
	expect(0, 128)
	p.setReport(false, []byte{0, 0, 3, 25})
	expect(0, 64)
	p.setReport(false, []byte{2, 0, 2, 0})
	expect(0, 0)
	p.mu.Lock()
	if p.timer != nil {
		t.Error("stop left an idle timer")
	}
	p.mu.Unlock()
}

func TestMacHIDGamepadCutoffAndReassignment(t *testing.T) {
	router := &padRouter{}
	p := newMacHIDPad(router, 1)
	defer p.close()
	if !p.setReport(false, []byte{3, 100, 3, 50}) {
		t.Fatal("play")
	}
	p.mu.Lock()
	now := time.Now()
	// Move only the strong motor to the end of its allowed duration.
	p.motors[0].start = now.Add(-2 * time.Second)
	p.updateLocked(now)
	if p.last != [2]byte{0, 128} || p.timer == nil {
		t.Error("early cutoff of the other motor")
	}
	p.mu.Unlock()
	p.setReport(false, []byte{3, 50, 1, 0})
	p.expire() // late wakeup for the previous report
	p.mu.Lock()
	if p.last != [2]byte{128, 128} {
		t.Error("stale timer stopped a retrigger")
	}
	p.updateLocked(time.Now().Add(3 * time.Second))
	if p.last != [2]byte{} || p.timer != nil {
		t.Error("continuous effect did not expire")
	}
	p.mu.Unlock()
	replacement := newMacHIDPad(router, 1)
	owner := &padBinding{peer: &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 4)}, device: replacement}
	router.slots[1].Store(owner)
	defer router.closeAll()
	p.setReport(false, []byte{3, 100, 3, 100})
	owner.feedback.Lock()
	if owner.motors != [2]byte{} || owner.wake != nil {
		t.Error("late callback reached a different owner")
	}
	owner.feedback.Unlock()
}

func TestMacHIDGamepadCancelWhileReporting(t *testing.T) {
	p := newMacHIDPad(&padRouter{}, 0)
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var feature [macFeatureSize]byte
			for range 128 {
				p.feature(&feature)
				p.setReport(false, []byte{3, 100, 3, 100})
				p.expire()
			}
		}()
	}
	p.close()
	wg.Wait()
	if p.timer != nil || p.last != [2]byte{} || p.feature(&[macFeatureSize]byte{}) || p.setReport(false, []byte{3, 100, 3, 100}) {
		t.Fatal("feedback survived cancellation")
	}
}

func TestMacHIDGamepadReportBridge(t *testing.T) {
	p := newMacHIDPad(&padRouter{}, 0)
	defer p.close()
	token := uintptr(cgo.NewHandle(p))
	defer xdeskPadReleased(token)
	var buf [macFeatureSize + 1]byte
	buf[macFeatureSize] = 0xff
	if xdeskPadFeature(token, &buf[0], macFeatureSize-1) != 0 ||
		xdeskPadFeature(token, nil, macFeatureSize) != 0 ||
		xdeskPadFeature(token, &buf[0], int64(len(buf))) != macFeatureSize ||
		buf[macFeatureSize] != 0xff || buf[4] != 2 || buf[9] != 2 {
		t.Fatal("feature callback ignored caller buffer length")
	}
	buf[4] = 3
	if xdeskPadSet(token, 1, &buf[0], macFeatureSize) != 1 ||
		xdeskPadSet(token, 0, &buf[0], macFeatureSize) != 0 ||
		xdeskPadSet(token, 1, &buf[0], -1) != 0 {
		t.Fatal("wrong feature/output shape")
	}
	report := [macOutputSize]byte{3, 100, 3, 20}
	if xdeskPadSet(token, 0, &report[0], macOutputSize) != 1 || p.last != [2]byte{255, 51} {
		t.Fatal("output callback rejected a valid report")
	}
	p.close()
	if xdeskPadSet(token, 0, &report[0], macOutputSize) != 0 || xdeskPadFeature(token, &buf[0], macFeatureSize) != 0 {
		t.Fatal("in-flight report survived close")
	}
}

func TestMacHIDGamepadPermissionNotice(t *testing.T) {
	if VirtualGamepadEntitled() {
		t.Skip("never create a virtual device on a signed test host")
	}
	device, notice := (&Agent{}).openGamepad(&peerSession{rootCtx: t.Context()}, 0)
	if device != nil || notice != "gamepad_mac_permission" {
		t.Fatalf("entitlement missing, got %T and %q", device, notice)
	}
}
