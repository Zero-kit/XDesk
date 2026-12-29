package hostagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/gamepad"
	"xdesk/server/internal/stream"
)

func TestPowerLockAcknowledgesOnlyConfirmedState(t *testing.T) {
	old := lockWorkstationFunc
	defer func() { lockWorkstationFunc = old }()
	ps := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 2)}
	for _, outcome := range []error{errors.New("denied"), nil} {
		lockWorkstationFunc = func() error { return outcome }
		new(Agent).handlePowerAction(ps, "lock")
		if len(ps.relayCtrlCh) != 1 {
			t.Fatal("missing power acknowledgement")
		}
		var ack struct {
			OK                  bool
			Error, Type, Action string
		}
		if err := json.Unmarshal((<-ps.relayCtrlCh)[1:], &ack); err != nil {
			t.Fatal(err)
		}
		if ack.Type != "system.power.ack" || ack.Action != "lock" || ack.OK != (outcome == nil) || ack.Error != errString(outcome) {
			t.Fatalf("ack=%+v", ack)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(verifySessionLock(ctx, func() bool { return false }), context.Canceled) {
		t.Fatal("unconfirmed lock acknowledged")
	}
	if err := verifySessionLock(t.Context(), func() bool { return true }); err != nil {
		t.Fatal(err)
	}
}

func TestConfirmedDeviceCodecs(t *testing.T) {
	a := new(Agent)
	initial := a.confirmedCodecs()
	if initial != "" {
		t.Fatal("advertised untested encoders")
	}
	hb, _ := json.Marshal(signalingEnvelope{Type: "device.heartbeat", Codecs: &initial})
	unrelated, _ := json.Marshal(signalingEnvelope{Type: "rtc.ice"})
	if !bytes.Contains(hb, []byte(`"codecs":""`)) || bytes.Contains(unrelated, []byte(`"codecs"`)) {
		t.Fatal("stale encoder state cannot be cleared")
	}
	for _, codec := range []string{"", codecAV1, "unknown", codecH264, codecHEVC, codecHEVC} {
		a.recordCodec(codec)
	}
	if got := a.confirmedCodecs(); got != "H.264,H.265,AV1" {
		t.Fatal(got)
	}
}

func TestConfirmedChromaFromSPS(t *testing.T) {
	// Minimal SPS prefixes through seq_parameter_set_id / chroma_format_idc.
	avc444 := []byte{0, 0, 0, 1, 0x67, 244, 0, 40, 0x90}
	avc420 := []byte{0, 0, 0, 1, 0x67, 100, 0, 40, 0xa0}
	hevc := append([]byte{0, 0, 1, 0x42, 1, 1, 4}, bytes.Repeat([]byte{0x55}, 11)...)
	hevc = append(hevc, 0x90)
	if !stream.Chroma444SPS(avc444, codecH264) || !stream.Chroma444SPS(hevc, codecHEVC) || stream.Chroma444SPS(avc420, codecH264) || stream.Chroma444SPS(avc444, codecAV1) {
		t.Fatal("incorrect chroma confirmation")
	}
	for n := range avc444 {
		if stream.Chroma444SPS(avc444[:n], codecH264) {
			t.Fatal("truncated SPS")
		}
	}
	for _, data := range [][]byte{avc444, avc420} {
		var got capture.State
		ctx := capture.WithOptions(t.Context(), capture.Options{Chroma444: true})
		ctx = capture.WithObserver(ctx, func(s capture.State) { got = s })
		w := capture.ObserveCLI(ctx, &recordingSampleWriter{}, "FFmpeg(h264_nvenc_444)", 60, 5000, 0, codecH264)
		if err := w.WriteSample(media.Sample{Data: data}); err != nil {
			t.Fatal(err)
		}
		if got.EncodedCodec != codecH264 || got.Chroma444 != bytes.Equal(data, avc444) {
			t.Fatalf("pipeline name overrode bitstream: %+v", got)
		}
	}
}

func TestUnsupportedGamepadNotifiesOnce(t *testing.T) {
	ps := &peerSession{rootCtx: t.Context(), relayCtrlCh: make(chan []byte, 4)}
	var router gamepad.Router
	ps.pads = router.Bind(t.Context(), func() bool { return true }, func(raw []byte) bool { return ps.sendControl(ps.rootCtx, raw, false, false) })
	for i := range 3 {
		p := stream.GamepadState{Index: 0, Buttons: uint16(i)}.Encode(uint32(i + 1))
		ps.handleInputPacket(p[:])
	}
	if len(ps.relayCtrlCh) != 1 || !bytes.Contains(<-ps.relayCtrlCh, []byte(`"message_code":"gamepad_unsupported"`)) {
		t.Fatal("expected one localized notice")
	}
}

func TestLinuxKeysymMapping(t *testing.T) {
	for vk, want := range map[uint16]uint32{0x2c: 0xff61, 0x2d: 0xff63, 0x2e: 0xffff, 0x43: 'c', 0xba: ';', 0xbb: '=', 0xbc: ',', 0xbd: '-', 0xbe: '.', 0xbf: '/', 0xc0: 0x60, 0xdb: '[', 0xdc: 0x5c, 0xdd: ']', 0xde: 0x27, 0x70: 0xffbe, 0xff: 0, 256: 0} {
		if got := linuxKeysym(vk); got != want {
			t.Errorf("vk=%x got %x, want %x", vk, got, want)
		}
	}
}

func TestPortalInputIsScopedToPeer(t *testing.T) {
	type event struct {
		kind byte
		x, y float64
	}
	var first, second []event
	a, b := &peerSession{rootCtx: t.Context()}, &peerSession{rootCtx: t.Context()}
	bind := func(ps *peerSession, out *[]event) {
		ps.portal.Store(&portalInput{send: func(k byte, x, y float64) { *out = append(*out, event{k, x, y}) }})
	}
	bind(a, &first)
	bind(b, &second)
	h := heldInputs{send: heldControl.inject}
	for _, ps := range []*peerSession{a, b} {
		h.set(ps, heldControl{button: 2}, true)
		h.set(ps, heldControl{button: 2}, true)
	}
	h.release(a)
	if len(first) != 2 || len(second) != 1 || first[0] != (event{'B', 0x111, 1}) || first[1].y != 0 {
		t.Fatal(first, second)
	}
	b.mouseAbsolute(.25, .75)
	b.injectText("中", b.portal.Load())
	h.release(b)
	if len(second) != 5 || second[1] != (event{'A', .25, .75}) || second[2] != (event{'K', 0x1000000 + '中', 1}) || second[3].y != 0 || second[4].y != 0 {
		t.Fatal(second)
	}
}

func TestPortalInputBlockedAndRetired(t *testing.T) {
	var events []bool
	h := heldInputs{send: func(c heldControl, down bool) {
		if c.portal == nil || c.portal == blockedPortalInput {
			t.Fatal("input outside authorized session")
		}
		events = append(events, down)
	}}
	ps := &peerSession{rootCtx: t.Context()}
	key := heldControl{vk: 'A'}
	ps.portal.Store(blockedPortalInput)
	h.set(ps, key, true)
	ps.injectText("unauthorized", ps.portal.Load())
	pad := stream.GamepadState{Index: 0, Buttons: 1}.Encode(1)
	ps.handleInputPacket(pad[:])
	if ps.gamepadSeq[0] != 0 || ps.activeGamepads.Load() != 0 {
		t.Fatal("unauthorized gamepad")
	}
	if len(h.owners) != 0 || len(events) != 0 {
		t.Fatal("blocked input acquired ownership")
	}
	old, next := new(portalInput), new(portalInput)
	ps.portal.Store(old)
	h.set(ps, key, true)
	ps.portal.Store(next)
	h.set(ps, key, true)
	h.endPortal(ps, old)
	if ps.portal.Load() != next || len(h.owners) != 1 {
		t.Fatal("retired the wrong capture generation")
	}
	h.endPortal(ps, next)
	h.set(ps, key, true)
	if ps.portal.Load() != blockedPortalInput || len(h.owners) != 0 || len(events) != 4 || !events[0] || !events[1] || events[2] || events[3] {
		t.Fatalf("authorization leak after exit: %v", events)
	}
}
