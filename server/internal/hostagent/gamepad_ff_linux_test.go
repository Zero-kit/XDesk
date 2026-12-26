//go:build linux

package hostagent

import (
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestLinuxGamepadFFLayout(t *testing.T) {
	bits64 := unsafe.Sizeof(uintptr(0)) == 8
	begin, end := uintptr(0xc06055c8), uintptr(0x406055c9)
	if bits64 {
		begin, end = 0xc06855c8, 0x406855c9
	}
	if unsafe.Offsetof(ffEffect{}.Rumble) != 16 || unsafe.Offsetof(ffEffect{}.Length) != 10 ||
		uiBeginFFUpload != begin || uiEndFFUpload != end ||
		uiBeginFFErase != 0xc00c55ca || uiEndFFErase != 0x400c55cb {
		t.Fatalf("incorrect ff_effect ABI: upload=%#x,%#x erase=%#x,%#x", uiBeginFFUpload, uiEndFFUpload, uiBeginFFErase, uiEndFFErase)
	}
}

func testLinuxRumble(id int16, strong, weak, length, delay uint16) ffEffect {
	e := ffEffect{Type: ffRumble, ID: id, Length: length, Delay: delay}
	e.Rumble.Strong, e.Rumble.Weak = strong, weak
	return e
}

func TestLinuxGamepadFFTransactions(t *testing.T) {
	var m ffMixer
	now := time.Unix(1, 0)
	e := testLinuxRumble(5, 0xabcd, 0x1234, 0, 0)
	var completed []int32
	eraseID := uint32(5)
	var endErr error
	call := func(cmd uintptr, arg unsafe.Pointer) error {
		switch cmd {
		case uiBeginFFUpload:
			u := (*ffUpload)(arg)
			if u.RequestID != 0 {
				t.Fatal("upload request ID")
			}
			u.Effect = e
		case uiEndFFUpload:
			u := (*ffUpload)(arg)
			if u.RequestID != 0 || u.Effect != e {
				t.Fatal("upload completion")
			}
			completed = append(completed, u.Retval)
			return endErr
		case uiBeginFFErase:
			x := (*ffErase)(arg)
			if x.RequestID != 12 {
				t.Fatal("erase request ID")
			}
			x.EffectID = eraseID
		case uiEndFFErase:
			x := (*ffErase)(arg)
			if x.RequestID != 12 || x.EffectID != eraseID {
				t.Fatal("erase completion")
			}
			completed = append(completed, x.Retval)
			return endErr
		default:
			t.Fatalf("unexpected ioctl %#x", cmd)
		}
		return nil
	}
	upload := linuxInputEvent{Type: evUInput, Code: uiFFUpload}
	erase := linuxInputEvent{Type: evUInput, Code: uiFFErase, Value: 12}
	play := linuxInputEvent{Type: evFF, Code: 5, Value: 1}
	handle := func(ev linuxInputEvent) {
		t.Helper()
		if err := m.handle(ev, now, call); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want rumbleLevel) {
		t.Helper()
		if got, next := m.mix(now); got != want || !next.IsZero() {
			t.Fatalf("got %v next %v, want %v no timer", got, next, want)
		}
	}
	handle(play)
	handle(upload)
	check(rumbleLevel{})
	handle(play)
	check(rumbleLevel{0xab, 0x12})
	e.Rumble.Weak = 0xffff
	handle(upload)
	check(rumbleLevel{0xab, 0xff})
	e.Type = 0x51 // FF_PERIODIC is not advertised
	handle(upload)
	e.Type = ffRumble
	e.ID = -1
	handle(upload)
	e.ID = ffEffectCount
	handle(upload)
	eraseID = ffEffectCount
	handle(erase)
	check(rumbleLevel{0xab, 0xff})
	endErr = syscall.EIO
	eraseID = 5
	if err := m.handle(erase, now, call); err != endErr {
		t.Fatal("missing end error")
	}
	check(rumbleLevel{0xab, 0xff})
	endErr = nil
	handle(erase)
	handle(play)
	check(rumbleLevel{})
	bad := -int32(syscall.EINVAL)
	want := []int32{0, 0, bad, bad, bad, bad, 0, 0}
	if len(completed) != len(want) {
		t.Fatalf("unbalanced ioctls: %v", completed)
	}
	for i, value := range want {
		if completed[i] != value {
			t.Fatalf("ioctl %d retval %d, want %d", i, completed[i], value)
		}
	}
}

func TestLinuxGamepadFFPlayback(t *testing.T) {
	var m ffMixer
	start := time.Unix(1, 0)
	ms := func(n int) time.Time { return start.Add(time.Duration(n) * time.Millisecond) }
	check := func(at int, want rumbleLevel, deadline int) {
		t.Helper()
		var target time.Time
		if deadline > 0 {
			target = ms(deadline)
		}
		got, next := m.mix(ms(at))
		if got != want || !next.Equal(target) {
			t.Fatalf("at %dms got %v next %v, want %v next %v", at, got, next, want, target)
		}
	}
	m[0].effect = testLinuxRumble(0, 0xf500, 0x2200, 20, 10)
	m[1].effect = testLinuxRumble(1, 0x2000, 0x3400, 12, 0)
	m.handle(linuxInputEvent{Type: evFF, Code: 0, Value: 2}, start, nil)
	check(0, rumbleLevel{}, 10)
	check(10, rumbleLevel{0xf5, 0x22}, 30)
	m.handle(linuxInputEvent{Type: evFF, Code: 1, Value: 2}, ms(12), nil)
	check(12, rumbleLevel{0xff, 0x56}, 30)
	check(30, rumbleLevel{0x20, 0x34}, 36)
	check(36, rumbleLevel{}, 40)
	check(40, rumbleLevel{0xf5, 0x22}, 60)
	check(60, rumbleLevel{}, 0)
	m[1].effect = testLinuxRumble(1, 0, 0xffff, 0, 5)
	m.handle(linuxInputEvent{Type: evFF, Code: 1, Value: 1}, ms(70), nil)
	check(72, rumbleLevel{}, 75)
	check(5000, rumbleLevel{0, 0xff}, 0)
	m.handle(linuxInputEvent{Type: evFF, Code: 1, Value: 0}, ms(5001), nil)
	check(5001, rumbleLevel{}, 0)
}

func linuxPadPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	return r, w
}

func TestLinuxGamepadFFReader(t *testing.T) {
	r, w := linuxPadPipe(t)
	var pads linuxGamepads
	levels := make(chan rumbleLevel, 8)
	pads.rumble = func(index int, large, small uint8) {
		if index != 2 {
			t.Errorf("unexpected index %d", index)
		}
		levels <- rumbleLevel{large, small}
	}
	pads.slots[2].file = r
	done := make(chan struct{})
	go func() {
		defer close(done)
		pads.readFeedback(2, r, func(cmd uintptr, arg unsafe.Pointer) error {
			if cmd == uiBeginFFUpload {
				u := (*ffUpload)(arg)
				u.Effect = testLinuxRumble(3, 0x4400, 0x2200, uint16(u.RequestID), 0)
			}
			return nil
		})
	}()
	start := func(duration int32) {
		t.Helper()
		err := emitUInputBatch(w, []linuxInputEvent{
			{Type: evUInput, Code: uiFFUpload, Value: duration},
			{Type: evFF, Code: 3, Value: 1},
			{Type: evFF, Code: 3, Value: 1},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(level rumbleLevel) {
		t.Helper()
		select {
		case got := <-levels:
			if got != level {
				t.Fatalf("got %v want %v", got, level)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no rumble %v", level)
		}
	}
	start(60)
	want(rumbleLevel{0x44, 0x22})
	want(rumbleLevel{}) // wake on deadline even without more input
	start(0)
	want(rumbleLevel{0x44, 0x22})
	if err := emitUInputBatch(w, []linuxInputEvent{{Type: evFF, Code: 3}}); err != nil {
		t.Fatal(err)
	}
	want(rumbleLevel{})
	pads.Lock()
	pads.releaseLocked(2)
	pads.Unlock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("reader blocked after release")
	}
	if pads.slots[2].file != nil || pads.slots[2].inputOnly {
		t.Fatal("normal release poisoned the next controller")
	}
}

func TestLinuxGamepadFFInputOnly(t *testing.T) {
	r, _ := linuxPadPipe(t)
	var pads linuxGamepads
	calls := 0
	got := pads.openLocked(0, func(ff bool) (*os.File, error) {
		calls++
		if ff {
			return nil, syscall.EACCES
		}
		return r, nil
	})
	if got != r || calls != 2 || !pads.slots[0].inputOnly {
		t.Fatal("did not fall back to write-only input")
	}
	pads.releaseLocked(0)
	if pads.slots[0].inputOnly {
		t.Fatal("fallback retained after disconnect")
	}
}

func TestLinuxGamepadFFReaderFailure(t *testing.T) {
	r, w := linuxPadPipe(t)
	var pads linuxGamepads
	pads.slots[0].file = r
	pads.slots[0].motors = rumbleLevel{0xff, 0}
	stop := make(chan rumbleLevel, 1)
	pads.rumble = func(_ int, large, small uint8) { stop <- rumbleLevel{large, small} }
	err := emitUInputBatch(w, []linuxInputEvent{{Type: evUInput, Code: uiFFUpload}})
	if err != nil {
		t.Fatal(err)
	}
	pads.readFeedback(0, r, func(uintptr, unsafe.Pointer) error { return syscall.EIO })
	if pads.slots[0].file != nil || !pads.slots[0].inputOnly {
		t.Fatal("failed FF device still active")
	}
	select {
	case level := <-stop:
		if level != (rumbleLevel{}) {
			t.Fatalf("motors still running: %v", level)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing stop on reader error")
	}
}

func TestLinuxGamepadFFSlotReuse(t *testing.T) {
	old, w := linuxPadPipe(t)
	current, _ := linuxPadPipe(t)
	var pads linuxGamepads
	pads.slots[0].file = old
	pads.slots[0].motors = rumbleLevel{0x11, 0}
	var delivered []rumbleLevel
	pads.rumble = func(_ int, large, small uint8) { delivered = append(delivered, rumbleLevel{large, small}) }
	// A reader already processing an upload can finish after the old
	// device was released and the same physical slot was reassigned.
	entered, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	err := emitUInputBatch(w, []linuxInputEvent{{Type: evUInput, Code: uiFFUpload}, {Type: evFF, Value: 1}})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(done)
		pads.readFeedback(0, old, func(cmd uintptr, arg unsafe.Pointer) error {
			if cmd == uiBeginFFUpload {
				(*ffUpload)(arg).Effect = testLinuxRumble(0, 0xffff, 0xffff, 0, 0)
				close(entered)
				<-resume
			}
			return nil
		})
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("reader did not start upload")
	}
	pads.Lock()
	pads.releaseLocked(0)
	pads.slots[0].file = current
	pads.Unlock()
	close(resume)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("old reader did not exit")
	}
	if len(delivered) != 1 || delivered[0] != (rumbleLevel{}) || pads.slots[0].file != current || pads.slots[0].inputOnly {
		t.Fatalf("old feedback leaked into new slot: %v", delivered)
	}
}
