package stream

const (
	codecHEVC = "hevc"
	codecH264 = "h264"
)

// HDR10SPS checks a HEVC access unit for Main10 PQ BT.2020. MFT drivers may
// accept Main10 attributes but encode 8-bit pictures or omit the VUI.
func HDR10SPS(frame []byte) bool {
	var rbsp [4096]byte
	r := spsReader{data: spsRBSP(frame, codecHEVC, rbsp[:])}
	return r.hevcVUI(2, 2) && r.videoColor(9, 16, 9)
}

// Chroma444SPS checks the encoded chroma_format_idc instead of inferring support from a
// requested FFmpeg profile or a successful VideoToolbox property setter.
func Chroma444SPS(frame []byte, codec string) bool {
	var rbsp [4096]byte
	r := spsReader{data: spsRBSP(frame, codec, rbsp[:])}
	switch codec {
	case codecH264:
		switch r.bits(8) {
		case 44, 100, 110, 122, 244: // Profiles with a chroma_format_idc field.
		default:
			return false
		}
		r.bits(16)
	case codecHEVC:
		if _, _, ok := r.hevcProfile(); !ok {
			return false
		}
	default:
		return false
	}
	r.ue()
	return r.ue() == 3 && !r.invalid
}

func spsPayload(frame []byte, codec string) []byte {
	for nalu := range AnnexBNALUs(frame) {
		switch codec {
		case codecHEVC:
			if len(nalu) < 3 || nalu[0]>>1&63 != 33 {
				continue
			}
			nalu = nalu[2:]
		case codecH264:
			if len(nalu) < 2 || nalu[0]&31 != 7 {
				continue
			}
			nalu = nalu[1:]
		default:
			return nil
		}
		return nalu
	}
	return nil
}

func spsRBSP(frame []byte, codec string, dst []byte) []byte {
	return unescapeSPS(spsPayload(frame, codec), dst, nil)
}

// Optionally keep the original byte offsets for in-place VUI edits.
func unescapeSPS(payload, dst []byte, offsets []uint16) []byte {
	n, zeros := 0, 0
	for i, b := range payload {
		if n == len(dst) {
			return nil
		}
		if zeros == 2 && b == 3 {
			zeros = 0
			continue
		}
		if offsets != nil {
			offsets[n] = uint16(i)
		}
		dst[n] = b
		n++
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return dst[:n]
}

type spsReader struct {
	data    []byte
	pos     int
	invalid bool
}

func (r *spsReader) bits(n int) int {
	if r.invalid || n < 0 || r.pos+n > 8*len(r.data) {
		r.invalid = true
		return 0
	}
	x := 0
	for ; n > 0; n-- {
		x = x<<1 | int(r.data[r.pos/8]>>(7-r.pos%8)&1)
		r.pos++
	}
	return x
}

func (r *spsReader) ue() int {
	for n := 0; n < 31; n++ {
		if r.bits(1) != 0 {
			return (1 << n) - 1 + r.bits(n)
		}
		if r.invalid {
			break
		}
	}
	r.invalid = true
	return 0
}

// Rec. H.265 sections 7.3.2.2.1, 7.3.3 and E.2.1.
func (r *spsReader) hevcProfile() (int, int, bool) {
	r.bits(4)
	layers := r.bits(3)
	r.bits(1)
	profile := r.bits(8) & 31
	if layers > 6 {
		return 0, 0, false
	}
	r.bits(88) // compatibility, constraints and general_level_idc
	if layers > 0 {
		flags := r.bits(16)
		for i := 0; i < layers; i++ {
			if flags&0x8000 != 0 {
				r.bits(88)
			}
			if flags&0x4000 != 0 {
				r.bits(8)
			}
			flags <<= 2
		}
	}
	return profile, layers, !r.invalid
}

func (r *spsReader) hevcVUI(wantProfile, depthMinus8 int) bool {
	profile, layers, ok := r.hevcProfile()
	if !ok || profile != wantProfile {
		return false
	}
	r.ue() // SPS id
	if r.ue() != 1 || r.ue() == 0 || r.ue() == 0 {
		return false
	} // chroma format and dimensions
	if r.bits(1) != 0 {
		for range 4 {
			r.ue()
		}
	}
	if r.ue() != depthMinus8 || r.ue() != depthMinus8 {
		return false
	}
	pocBits := 4 + r.ue()
	if pocBits > 16 {
		return false
	}
	start := layers
	if r.bits(1) != 0 {
		start = 0
	}
	for i := start; i <= layers; i++ {
		r.ue()
		r.ue()
		r.ue()
	}
	for range 6 {
		r.ue()
	} // coding and transform block sizes
	if r.bits(1) != 0 && r.bits(1) != 0 {
		return false
	} // custom scaling list
	r.bits(2)
	if r.bits(1) != 0 {
		r.bits(8)
		r.ue()
		r.ue()
		r.bits(1)
	} // PCM
	sets := r.ue()
	if sets > 64 {
		return false
	}
	previous := 0
	for i := 0; i < sets; i++ {
		if i > 0 && r.bits(1) != 0 {
			r.bits(1)
			r.ue()
			count := 0
			for j := 0; j <= previous; j++ {
				if r.bits(1) != 0 || r.bits(1) != 0 {
					count++
				}
			}
			previous = count
		} else {
			neg, pos := r.ue(), r.ue()
			if neg > 16 || pos > 16 || neg+pos > 16 {
				return false
			}
			previous = neg + pos
			for range previous {
				r.ue()
				r.bits(1)
			}
		}
	}
	if r.bits(1) != 0 {
		n := r.ue()
		if n > 32 {
			return false
		}
		r.bits(n * (pocBits + 1))
	}
	r.bits(2)
	return r.bits(1) != 0 && !r.invalid // vui_parameters_present_flag
}

// AVC and HEVC share the same VUI prefix through matrix_coefficients.
func (r *spsReader) videoColor(primaries, transfer, matrix int) bool {
	if r.bits(1) != 0 && r.bits(8) == 255 {
		r.bits(32)
	}
	if r.bits(1) != 0 {
		r.bits(1)
	}
	if r.bits(1) == 0 {
		return false
	} // video_signal_type_present_flag
	r.bits(3)
	return r.bits(1) == 0 && r.bits(1) == 1 && r.bits(8) == primaries && r.bits(8) == transfer && r.bits(8) == matrix && !r.invalid
}
