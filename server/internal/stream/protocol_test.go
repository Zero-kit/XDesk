package stream

import (
	"math"
	"net"
	"testing"
)

func TestBinaryInputRoundTrip(t *testing.T) {
	rel := EncodeMouseRel(-42, 137)
	if m, ok := DecodeBinaryInput(rel[:]); !ok || m != (MouseReport{Kind: InputBinMouseRel, DX: -42, DY: 137}) {
		t.Fatalf("mouse rel roundtrip failed: %+v", m)
	}
	abs := EncodeMouseAbs(0.25, 0.75, 0x12345678)
	if abs != [9]byte{0x11, 0x40, 0x00, 0xbf, 0xff, 0x12, 0x34, 0x56, 0x78} {
		t.Fatalf("absolute pointer wire vector: %x", abs)
	}
	if m, ok := DecodeBinaryInput(abs[:]); !ok || m.Kind != InputBinMouseAbs || m.PointerSeq != 0x12345678 || math.Abs(m.X-.25) > 0.0001 || math.Abs(m.Y-.75) > 0.0001 {
		t.Fatalf("mouse abs roundtrip failed: %+v", m)
	}
	whl := EncodeMouseWheel(120, -240)
	if m, ok := DecodeBinaryInput(whl[:]); !ok || m != (MouseReport{Kind: InputBinMouseWheel, DX: 120, DY: -240}) {
		t.Fatalf("mouse wheel roundtrip failed: %+v", m)
	}
	zero := EncodeMouseAbs(0, 1, 0)
	for _, raw := range [][]byte{[]byte(`{"t":"mr","dx":1,"dy":2}`), nil, abs[:5], abs[:8], append(abs[:], 0), zero[:], append(rel[:], 0), append(whl[:], 0)} {
		if _, ok := DecodeBinaryInput(raw); ok || IsBinaryInput(raw) {
			t.Fatalf("invalid pointer accepted: %x", raw)
		}
	}

	state := GamepadState{Index: 2, Buttons: 0x9401, LT: 200, RT: 15, LX: -32768, LY: 32767, RX: -1234, RY: 5678}
	gp := state.Encode(0x12345678)
	if gp != [18]byte{0x13, 2, 0x94, 1, 200, 15, 0x80, 0, 0x7f, 0xff, 0xfb, 0x2e, 0x16, 0x2e, 0x12, 0x34, 0x56, 0x78} {
		t.Fatalf("unexpected gamepad wire format %x", gp)
	}
	if got, seq, ok := DecodeBinaryGamepad(gp[:]); !ok || got != state || seq != 0x12345678 {
		t.Fatalf("gamepad roundtrip failed: ok=%v state=%+v sequence=%d", ok, got, seq)
	}
}

func TestAllowICEIP(t *testing.T) {
	blocked := []string{"198.18.0.1", "198.18.12.34", "198.19.255.254"}
	for _, s := range blocked {
		ip := net.ParseIP(s)
		if !IsProxyFakeIP(ip) || AllowICEIP(ip) {
			t.Fatalf("expected %s to be filtered as proxy Fake-IP", s)
		}
	}
	allowed := []string{"192.168.1.1", "10.0.0.5", "100.64.0.1", "127.0.0.1", "198.17.255.254", "198.20.0.1", "2001:db8::1", "::1"}
	for _, s := range allowed {
		ip := net.ParseIP(s)
		if IsProxyFakeIP(ip) || !AllowICEIP(ip) {
			t.Fatalf("expected %s to be allowed", s)
		}
	}
}

func TestBinaryInputOnMixedControlChannel(t *testing.T) {
	mouse := EncodeMouseAbs(.3, .6, 1)
	wheel := EncodeMouseWheel(1, -1)
	rel := EncodeMouseRel(1, 2)
	report := GamepadState{Index: 3, Buttons: 1}.Encode(^uint32(0))
	for _, pkt := range [][]byte{mouse[:], wheel[:], rel[:], report[:]} {
		if !IsBinaryInput(pkt) {
			t.Fatalf("missed input %x", pkt)
		}
	}
	zero := GamepadState{}.Encode(0)
	badSlot := GamepadState{Index: 4}.Encode(1)
	for _, pkt := range [][]byte{nil, []byte(`{"type":"key"}`), {1, 2, 3, 4, 5}, mouse[:4], report[:14], report[:17], append(report[:], 0), zero[:], badSlot[:]} {
		if _, _, ok := DecodeBinaryGamepad(pkt); ok || IsBinaryInput(pkt) {
			t.Fatalf("misclassified %x as input", pkt)
		}
	}
}

func TestOutboundCandidate(t *testing.T) {
	for _, s := range []string{"0.0.0.0", "127.0.0.1", "169.254.0.1", "::ffff:169.254.255.254", "224.0.0.1", "255.255.255.255", "198.18.0.0", "::ffff:198.19.255.255", "::1", "2001:db8::1"} {
		if ip := outboundCandidate(net.ParseIP(s)); ip != nil {
			t.Errorf("unexpected outbound IPv4 for %s: %s", s, ip)
		}
	}
	for _, s := range []string{"10.1.0.7", "100.64.0.2", "198.17.255.255", "198.20.0.0"} {
		if ip := outboundCandidate(net.ParseIP(s)); len(ip) != net.IPv4len || ip.String() != s {
			t.Errorf("expected outbound IPv4 %s, got %s", s, ip)
		}
	}
}
