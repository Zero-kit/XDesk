package stream

const (
	obuTypeSequenceHeader = 1
	obuTypeFrameHeader    = 3
	obuTypeTileGroup      = 4
	obuTypeFrame          = 6
)

// readLEB128 reads an unsigned LEB128 integer from b and returns (value, bytesRead, ok).
func readLEB128(b []byte) (uint64, int, bool) {
	var val uint64
	for i := 0; i < 8 && i < len(b); i++ {
		bt := b[i]
		val |= uint64(bt&0x7F) << (7 * i)
		if bt&0x80 == 0 {
			return val, i + 1, true
		}
	}
	return 0, 0, false
}

// IsAV1Keyframe inspects a raw AV1 OBU access unit and reports whether it
// contains a sequence header or a coded KEY_FRAME header.
func IsAV1Keyframe(data []byte) bool {
	return inspectAV1Keyframe(data, false)
}

// AV1DecoderReady requires a sequence header followed by a coded random-access frame.
func AV1DecoderReady(data []byte) bool {
	return inspectAV1Keyframe(data, true)
}

// NextAV1OBU returns slices into one low-overhead access unit. An OBU
// without a size field extends to the end of its containing buffer.
func NextAV1OBU(data []byte) (header, payload, rest []byte, ok bool) {
	if len(data) == 0 || data[0]&0x81 != 0 {
		return
	}
	n := 1
	if data[0]&4 != 0 {
		n++
	}
	if n > len(data) {
		return
	}
	header, data = data[:n], data[n:]
	if header[0]&2 == 0 {
		return header, data, nil, true
	}
	size, consumed, valid := readLEB128(data)
	if !valid || size > uint64(len(data)-consumed) {
		return
	}
	data = data[consumed:]
	return header, data[:int(size)], data[int(size):], true
}

func inspectAV1Keyframe(data []byte, requireSequence bool) bool {
	hasSequence, keyHeader := false, false
	for len(data) > 0 {
		header, payload, rest, ok := NextAV1OBU(data)
		if !ok {
			return false
		}
		data = rest
		obuType := (header[0] >> 3) & 0x0F
		if obuType == obuTypeSequenceHeader {
			if !requireSequence {
				return true
			}
			hasSequence = len(payload) > 0
			keyHeader = false
		}
		if (obuType == obuTypeFrameHeader || obuType == obuTypeFrame) && len(payload) > 0 {
			// Bit 7: show_existing_frame (0 means coded frame header follows)
			// Bits 6..5: frame_type (0 == KEY_FRAME)
			first := payload[0]
			showExisting := (first & 0x80) != 0
			frameType := (first >> 5) & 0x03
			isKey := !showExisting && frameType == 0
			if isKey && (!requireSequence || hasSequence && obuType == obuTypeFrame) {
				return true
			}
			keyHeader = hasSequence && isKey && obuType == obuTypeFrameHeader
		}
		if obuType == obuTypeTileGroup && keyHeader && len(payload) > 0 {
			return true
		}
	}
	return false
}
