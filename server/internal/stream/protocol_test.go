package stream

import (
	"math"
	"net"
	"testing"
)

func TestBinaryInputRoundTrip(t *testing.T) {
	rel := EncodeMouseRel(-42, 137)
	kind, dx, dy, _, _, ok := DecodeBinaryInput(rel[:])
	if !ok || kind != InputBinMouseRel || dx != -42 || dy != 137 {
		t.Fatalf("mouse rel roundtrip failed: ok=%v kind=%x dx=%d dy=%d", ok, kind, dx, dy)
	}

	abs := EncodeMouseAbs(0.25, 0.75)
	kind, _, _, nx, ny, ok := DecodeBinaryInput(abs[:])
	if !ok || kind != InputBinMouseAbs || math.Abs(nx-0.25) > 0.0001 || math.Abs(ny-0.75) > 0.0001 {
		t.Fatalf("mouse abs roundtrip failed: ok=%v kind=%x nx=%f ny=%f", ok, kind, nx, ny)
	}

	whl := EncodeMouseWheel(120, -240)
	kind, wx, wy, _, _, ok := DecodeBinaryInput(whl[:])
	if !ok || kind != InputBinMouseWheel || wx != 120 || wy != -240 {
		t.Fatalf("mouse wheel roundtrip failed: ok=%v kind=%x wx=%d wy=%d", ok, kind, wx, wy)
	}

	// Legacy JSON must not be treated as binary.
	if _, _, _, _, _, ok := DecodeBinaryInput([]byte(`{"t":"mr","dx":1,"dy":2}`)); ok {
		t.Fatalf("JSON packet should not decode as binary")
	}

	gp := EncodeGamepad(2, 0x9401, 200, 15, -32768, 32767, -1234, 5678)
	idx, btn, lt, rt, lx, ly, rx, ry, gok := DecodeBinaryGamepad(gp[:])
	if !gok || idx != 2 || btn != 0x9401 || lt != 200 || rt != 15 || lx != -32768 || ly != 32767 || rx != -1234 || ry != 5678 {
		t.Fatalf("gamepad roundtrip failed: ok=%v idx=%d btn=%x lt=%d rt=%d sticks=(%d,%d,%d,%d)", gok, idx, btn, lt, rt, lx, ly, rx, ry)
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
