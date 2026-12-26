package hostagent

const (
	codecH264 = "h264"
	codecHEVC = "hevc"
	codecAV1  = "av1"
)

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
// contains a sequence header or a non-existing KEY_FRAME header.
func IsAV1Keyframe(data []byte) bool {
	return inspectAV1Keyframe(data, false)
}

// A sequence header alone is useful to the transport but cannot recover video.
func av1DecoderReady(data []byte) bool {
	return inspectAV1Keyframe(data, true)
}

func inspectAV1Keyframe(data []byte, requireSequence bool) bool {
	hasSequence, keyHeader := false, false
	i := 0
	for i < len(data) {
		hdr := data[i]
		i++
		obuType := (hdr >> 3) & 0x0F
		hasExt := (hdr & 0x04) != 0
		hasSize := (hdr & 0x02) != 0
		if hasExt {
			if i >= len(data) {
				return false
			}
			i++
		}
		var payload []byte
		if hasSize {
			sz, n, ok := readLEB128(data[i:])
			if !ok {
				return false
			}
			i += n
			if uint64(len(data)-i) < sz {
				return false
			}
			payload = data[i : i+int(sz)]
			i += int(sz)
		} else {
			payload = data[i:]
			i = len(data)
		}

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
