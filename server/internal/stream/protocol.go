package stream

import (
	"encoding/binary"
	"errors"
	"math"
	"net"

	"xdesk/server/internal/product"
)

var ErrProtocolMismatch = errors.New("protocol version mismatch")

// Compact binary input frame types (< 0x20 so they never collide with '{' JSON frames).
const (
	// ProtocolVersion identifies the current signaling & control wire protocol.
	ProtocolVersion = 1

	InputBinMouseRel   byte = 0x10 // [0x10][dx:int16 BE][dy:int16 BE]
	InputBinMouseAbs   byte = 0x11 // [0x11][x:uint16 BE (0..65535)][y:uint16 BE (0..65535)]
	InputBinMouseWheel byte = 0x12 // [0x12][dx:int16 BE][dy:int16 BE]
	InputBinGamepad    byte = 0x13 // [0x13][idx:u8][btn:u16 BE][lt:u8][rt:u8][lx:i16 BE][ly:i16 BE][rx:i16 BE][ry:i16 BE]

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

func EncodeMouseAbs(nx, ny float64) [5]byte {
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
	var pkt [5]byte
	pkt[0] = InputBinMouseAbs
	binary.BigEndian.PutUint16(pkt[1:3], uint16(math.Round(nx*65535.0)))
	binary.BigEndian.PutUint16(pkt[3:5], uint16(math.Round(ny*65535.0)))
	return pkt
}

func EncodeMouseWheel(dx, dy int) [5]byte {
	var pkt [5]byte
	pkt[0] = InputBinMouseWheel
	binary.BigEndian.PutUint16(pkt[1:3], uint16(clampInt16(dx)))
	binary.BigEndian.PutUint16(pkt[3:5], uint16(clampInt16(dy)))
	return pkt
}

// DecodeBinaryInput parses a 5-byte compact binary input packet.
// Returns ok=false for JSON control packets and other frame types.
func DecodeBinaryInput(raw []byte) (kind byte, a, b int, nx, ny float64, ok bool) {
	if len(raw) != 5 {
		return 0, 0, 0, 0, 0, false
	}
	switch raw[0] {
	case InputBinMouseRel, InputBinMouseWheel:
		a = int(int16(binary.BigEndian.Uint16(raw[1:3])))
		b = int(int16(binary.BigEndian.Uint16(raw[3:5])))
		return raw[0], a, b, 0, 0, true
	case InputBinMouseAbs:
		nx = float64(binary.BigEndian.Uint16(raw[1:3])) / 65535.0
		ny = float64(binary.BigEndian.Uint16(raw[3:5])) / 65535.0
		return raw[0], 0, 0, nx, ny, true
	default:
		return 0, 0, 0, 0, 0, false
	}
}

// EncodeGamepad packs an XUSB controller report into a fixed 14-byte big-endian frame.
func EncodeGamepad(index int, buttons uint16, lt, rt uint8, lx, ly, rx, ry int16) [14]byte {
	var pkt [14]byte
	pkt[0] = InputBinGamepad
	pkt[1] = byte(index)
	binary.BigEndian.PutUint16(pkt[2:4], buttons)
	pkt[4] = lt
	pkt[5] = rt
	binary.BigEndian.PutUint16(pkt[6:8], uint16(lx))
	binary.BigEndian.PutUint16(pkt[8:10], uint16(ly))
	binary.BigEndian.PutUint16(pkt[10:12], uint16(rx))
	binary.BigEndian.PutUint16(pkt[12:14], uint16(ry))
	return pkt
}

// DecodeBinaryGamepad parses a 14-byte compact binary gamepad report.
func DecodeBinaryGamepad(raw []byte) (index int, buttons uint16, lt, rt uint8, lx, ly, rx, ry int16, ok bool) {
	if len(raw) != 14 || raw[0] != InputBinGamepad || raw[1] > 3 {
		return 0, 0, 0, 0, 0, 0, 0, 0, false
	}
	return int(raw[1]),
		binary.BigEndian.Uint16(raw[2:4]),
		raw[4],
		raw[5],
		int16(binary.BigEndian.Uint16(raw[6:8])),
		int16(binary.BigEndian.Uint16(raw[8:10])),
		int16(binary.BigEndian.Uint16(raw[10:12])),
		int16(binary.BigEndian.Uint16(raw[12:14])),
		true
}
