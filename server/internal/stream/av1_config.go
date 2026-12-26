package stream

// AV1Config builds an ISOBMFF AV1CodecConfigurationRecord from a low-overhead
// access unit for native SDR decoders. Limit configuration to bounded, Main
// profile, 8-bit 4:2:0 video. A keyframe is still required to start decoding.
func AV1Config(data []byte) (width, height int, av1C []byte, ok bool) {
	for len(data) > 0 {
		header, body, rest, valid := NextAV1OBU(data)
		if !valid {
			break
		}
		if header[0]>>3 == obuTypeSequenceHeader {
			// The configuration OBU must carry its own length. Even the
			// maximum operating-point table fits well below one KiB.
			if header[0]&2 == 0 || len(body) > 1024 || len(header) == 2 && header[1] != 0 {
				break
			}
			w, h, level, flags, valid := av1SequenceInfo(body)
			if !valid {
				break
			}
			sequence := data[:len(data)-len(rest)]
			record := make([]byte, 4+len(sequence))
			record[0], record[1], record[2] = 0x81, level, flags
			copy(record[4:], sequence)
			return w, h, record, true
		}
		// Do not accidentally borrow configuration from a later picture.
		if header[0]>>3 == obuTypeFrame || header[0]>>3 == obuTypeFrameHeader {
			break
		}
		data = rest
	}
	return 0, 0, nil, false
}

type av1Bits struct {
	data []byte
	pos  int
	bad  bool
}

func (b *av1Bits) take(n int) int {
	if b.bad || n > len(b.data)*8-b.pos {
		b.bad = true
		return 0
	}
	v := 0
	for end := b.pos + n; b.pos < end; b.pos++ {
		v = v<<1 | int((b.data[b.pos/8]>>(7-b.pos%8))&1)
	}
	return v
}

// AV1 sections 5.5.1-5.5.5. Parse all optional fields before color_config
// rather than inferring bit depth or subsampling from seq_profile alone.
func av1SequenceInfo(data []byte) (width, height int, level, flags byte, ok bool) {
	b := av1Bits{data: data}
	if b.take(5) != 0 { // Main profile, moving video, no reduced header
		return
	}
	delayBits := 0
	if b.take(1) != 0 { // timing_info
		if b.take(32) == 0 || b.take(32) == 0 {
			return
		}
		if b.take(1) != 0 {
			zeros := 0
			for b.take(1) == 0 {
				zeros++
				if zeros >= 32 || b.bad {
					return
				}
			}
			b.take(zeros) // num_ticks_per_picture_minus_1 (uvlc)
		}
		if b.take(1) != 0 { // decoder_model_info
			delayBits = b.take(5) + 1
			if b.take(32) == 0 {
				return
			}
			b.take(10)
		}
	}
	initialDelay := b.take(1) != 0
	points := b.take(5) + 1
	for i := 0; i < points; i++ {
		b.take(12)
		l := byte(b.take(5))
		if _, _, _, valid := av1LevelLimit(l); !valid {
			return
		}
		var tier byte
		if l > 7 {
			tier = byte(b.take(1))
		}
		if i == 0 {
			level, flags = l, tier<<7
		}
		if delayBits != 0 && b.take(1) != 0 {
			b.take(delayBits)
			b.take(delayBits)
			b.take(1)
		}
		if initialDelay && b.take(1) != 0 {
			b.take(4)
		}
	}
	widthBits, heightBits := b.take(4)+1, b.take(4)+1
	width, height = b.take(widthBits)+1, b.take(heightBits)+1
	maxWidth, maxHeight, maxSamples, _ := av1LevelLimit(level)
	if b.bad || width > maxWidth || height > maxHeight || width*height > maxSamples {
		return
	}
	if b.take(1) != 0 { // frame_id_numbers_present_flag
		if b.take(4)+b.take(3)+3 > 16 {
			return
		}
	}
	b.take(7) // superblock through enable_dual_filter
	orderHint := b.take(1) != 0
	if orderHint {
		b.take(2)
	}
	if b.take(1) != 0 || b.take(1) != 0 { // screen content tools
		if b.take(1) == 0 {
			b.take(1) // seq_force_integer_mv
		}
	}
	if orderHint {
		b.take(3)
	}
	b.take(3)           // superres, cdef, restoration
	if b.take(2) != 0 { // high_bitdepth or monochrome
		return
	}
	if b.take(1) != 0 {
		b.take(8) // color primaries
		transfer, matrix := b.take(8), b.take(8)
		if transfer == 16 || transfer == 18 || matrix == 0 {
			return // PQ, HLG, or RGB identity matrix
		}
	}
	b.take(1) // range
	position := byte(b.take(2))
	b.take(2)                                     // separate_uv_delta_q and film_grain_params_present
	if position == 3 || b.take(1) != 1 || b.bad { // trailing_one_bit
		return
	}
	for b.pos < len(data)*8 {
		if b.take(1) != 0 {
			return
		}
	}
	return width, height, level, flags | 0x0c | position, true
}

// AV1 Annex A.3. Reject undefined levels and the unbounded maximum level.
func av1LevelLimit(level byte) (maxWidth, maxHeight, maxSamples int, ok bool) {
	switch level {
	case 0:
		return 2048, 1152, 147456, true
	case 1:
		return 2816, 1584, 278784, true
	case 4:
		return 4352, 2448, 665856, true
	case 5:
		return 5504, 3096, 1065024, true
	case 8, 9:
		return 6144, 3456, 2359296, true
	case 12, 13, 14, 15:
		return 8192, 4352, 8912896, true
	case 16, 17, 18, 19:
		return 16384, 8704, 35651584, true
	}
	return 0, 0, 0, false
}
