package stream

import (
	"encoding/binary"
	"errors"
	"math"
	"net"

	"xdesk/server/internal/product"
)

var ErrProtocolMismatch = errors.New("invalid signaling handshake")

// Compact binary input frame types (< 0x20 so they never collide with '{' JSON frames).
const (
	InputBinMouseRel   byte = 0x10 // [0x10][dx:int16 BE][dy:int16 BE]
	InputBinMouseAbs   byte = 0x11 // [0x11][x:u16 BE][y:u16 BE][pointer_seq:u32 BE]
	InputBinMouseWheel byte = 0x12 // [0x12][dx:int16 BE][dy:int16 BE]
	InputBinGamepad    byte = 0x13 // [0x13][idx:u8][btn:u16 BE][lt:u8][rt:u8][lx:i16 BE][ly:i16 BE][rx:i16 BE][ry:i16 BE][seq:u32 BE]

	MouseAbsSize = 9
	GamepadSize  = 18

	// Single source of truth for file transfer size limit across hostagent and viewer.
	MaxTransferFileMB    = product.MaxTransferFileMB
	FileChunkBytes       = product.FileChunkBytes
	MaxTransferFileBytes = MaxTransferFileMB * 1024 * 1024
)

// IsProxyFakeIP reports whether ip falls in RFC 2544 benchmarking range 198.18.0.0/15,
// commonly assigned by local TUN/proxy adapters and never reachable as a real peer endpoint.
func IsProxyFakeIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	ip4 := ip.To4()
	return ip4 != nil && ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19)
}

// AllowICEIP filters out proxy Fake-IP addresses while keeping LAN, VPN/CGNAT (100.64.0.0/10), and IPv6.
func AllowICEIP(ip net.IP) bool {
	return !IsProxyFakeIP(ip)
}

func clampInt16(v int) int16 {
	if v > math.MaxInt16 {
		return math.MaxInt16
	}
	if v < math.MinInt16 {
		return math.MinInt16
	}
	return int16(v)
}

func EncodeMouseRel(dx, dy int) [5]byte {
	var pkt [5]byte
	pkt[0] = InputBinMouseRel
	binary.BigEndian.PutUint16(pkt[1:3], uint16(clampInt16(dx)))
	binary.BigEndian.PutUint16(pkt[3:5], uint16(clampInt16(dy)))
	return pkt
}

func EncodeMouseAbs(nx, ny float64, pointerSeq uint32) [MouseAbsSize]byte {
	if nx < 0 {
		nx = 0
	} else if nx > 1 {
		nx = 1
	}
	if ny < 0 {
		ny = 0
	} else if ny > 1 {
		ny = 1
	}
	var pkt [MouseAbsSize]byte
	pkt[0] = InputBinMouseAbs
	binary.BigEndian.PutUint16(pkt[1:3], uint16(math.Round(nx*65535.0)))
	binary.BigEndian.PutUint16(pkt[3:5], uint16(math.Round(ny*65535.0)))
	binary.BigEndian.PutUint32(pkt[5:], pointerSeq)
	return pkt
}

func EncodeMouseWheel(dx, dy int) [5]byte {
	var pkt [5]byte
	pkt[0] = InputBinMouseWheel
	binary.BigEndian.PutUint16(pkt[1:3], uint16(clampInt16(dx)))
	binary.BigEndian.PutUint16(pkt[3:5], uint16(clampInt16(dy)))
	return pkt
}

type MouseReport struct {
	Kind       byte
	DX, DY     int
	X, Y       float64
	PointerSeq uint32
}

// Absolute positions and positioned button events share a nonzero sequence.
// Relative motion and wheel reports remain additive five-byte packets.
func DecodeBinaryInput(raw []byte) (MouseReport, bool) {
	if len(raw) == 0 {
		return MouseReport{}, false
	}
	switch raw[0] {
	case InputBinMouseRel, InputBinMouseWheel:
		if len(raw) != 5 {
			return MouseReport{}, false
		}
		return MouseReport{Kind: raw[0],
			DX: int(int16(binary.BigEndian.Uint16(raw[1:3]))),
			DY: int(int16(binary.BigEndian.Uint16(raw[3:5])))}, true
	case InputBinMouseAbs:
		if len(raw) != MouseAbsSize {
			return MouseReport{}, false
		}
		seq := binary.BigEndian.Uint32(raw[5:])
		if seq == 0 {
			return MouseReport{}, false
		}
		return MouseReport{Kind: raw[0], PointerSeq: seq,
			X: float64(binary.BigEndian.Uint16(raw[1:3])) / 65535.0,
			Y: float64(binary.BigEndian.Uint16(raw[3:5])) / 65535.0}, true
	}
	return MouseReport{}, false
}

// IsBinaryInput identifies compact reports on a mixed control channel.
func IsBinaryInput(raw []byte) bool {
	if len(raw) > 0 && raw[0] == InputBinGamepad {
		return validGamepad(raw)
	}
	_, ok := DecodeBinaryInput(raw)
	return ok
}

// GamepadState contains one controller's XUSB state. Each route assigns its
// own nonzero sequence when sending or replaying this state.
type GamepadState struct {
	Index          int
	Buttons        uint16
	LT, RT         uint8
	LX, LY, RX, RY int16
}

func (g GamepadState) Encode(seq uint32) [GamepadSize]byte {
	var pkt [GamepadSize]byte
	pkt[0] = InputBinGamepad
	pkt[1] = byte(g.Index)
	binary.BigEndian.PutUint16(pkt[2:4], g.Buttons)
	pkt[4] = g.LT
	pkt[5] = g.RT
	binary.BigEndian.PutUint16(pkt[6:8], uint16(g.LX))
	binary.BigEndian.PutUint16(pkt[8:10], uint16(g.LY))
	binary.BigEndian.PutUint16(pkt[10:12], uint16(g.RX))
	binary.BigEndian.PutUint16(pkt[12:14], uint16(g.RY))
	binary.BigEndian.PutUint32(pkt[14:], seq)
	return pkt
}

func validGamepad(raw []byte) bool {
	return len(raw) == GamepadSize && raw[0] == InputBinGamepad && raw[1] < 4 && binary.BigEndian.Uint32(raw[14:]) != 0
}

func DecodeBinaryGamepad(raw []byte) (GamepadState, uint32, bool) {
	if !validGamepad(raw) {
		return GamepadState{}, 0, false
	}
	return GamepadState{
		Index:   int(raw[1]),
		Buttons: binary.BigEndian.Uint16(raw[2:4]),
		LT:      raw[4], RT: raw[5],
		LX: int16(binary.BigEndian.Uint16(raw[6:8])),
		LY: int16(binary.BigEndian.Uint16(raw[8:10])),
		RX: int16(binary.BigEndian.Uint16(raw[10:12])),
		RY: int16(binary.BigEndian.Uint16(raw[12:14])),
	}, binary.BigEndian.Uint32(raw[14:]), true
}
