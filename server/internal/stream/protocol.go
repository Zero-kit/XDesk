package stream

import (
	"encoding/binary"
	"math"
)

// Compact binary input frame types (< 0x20 so they never collide with '{' JSON frames).
const (
	InputBinMouseRel   byte = 0x10 // [0x10][dx:int16 BE][dy:int16 BE]
	InputBinMouseAbs   byte = 0x11 // [0x11][x:uint16 BE (0..65535)][y:uint16 BE (0..65535)]
	InputBinMouseWheel byte = 0x12 // [0x12][dx:int16 BE][dy:int16 BE]

	// Single source of truth for file transfer size limit across hostagent and viewer.
	MaxTransferFileMB    = 512
	MaxTransferFileBytes = MaxTransferFileMB * 1024 * 1024
)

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
// Returns ok=false for legacy JSON packets (which start with '{').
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
