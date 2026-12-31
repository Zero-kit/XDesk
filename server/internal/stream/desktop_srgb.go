package stream

// MarkDesktopSRGB corrects a hardware encoder's BT.709 transfer tag when
// the caller knows the NV12 pixels carry sRGB desktop values. Only call on
// an owned, limited-range SDR access unit, before handing it to any writer.
func MarkDesktopSRGB(frame []byte, hevc bool) bool {
	codec := codecH264
	if hevc {
		codec = codecHEVC
	}
	payload := spsPayload(frame, codec)
	var buf [4096]byte
	var offsets [len(buf)]uint16
	r := spsReader{data: unescapeSPS(payload, buf[:], offsets[:])}
	if hevc {
		if !r.hevcVUI(1, 0) {
			return false
		}
	} else if !r.avcVUI() {
		return false
	}
	if !r.videoColor(1, 1, 1) {
		return false
	}
	// The last two fields read were transfer_characteristics and matrix.
	// 1 -> 13 sets just bits 2 and 3. The surrounding 01 01 01 fields
	// already have a set bit every eight bits, so emulation prevention
	// bytes cannot be added or removed even for unaligned fields.
	transferStart := r.pos - 16
	for _, pos := range []int{transferStart + 4, transferStart + 5} {
		payload[offsets[pos/8]] |= 0x80 >> (pos % 8)
	}
	return true
}

// Rec. H.264 7.3.2.1.1, restricted to the MFT's 8-bit 4:2:0 profiles.
// Leave unknown parameter sets and custom scaling matrices untouched.
func (r *spsReader) avcVUI() bool {
	profile := r.bits(8)
	r.bits(16)
	if r.ue() > 31 {
		return false
	}
	switch profile {
	case 66, 77:
	case 100:
		if r.ue() != 1 || r.ue() != 0 || r.ue() != 0 || r.bits(2) != 0 {
			return false
		}
	default:
		return false
	}
	if r.ue() > 12 {
		return false
	} // log2_max_frame_num_minus4
	switch r.ue() { // pic_order_cnt_type
	case 0:
		if r.ue() > 12 {
			return false
		}
	case 1:
		r.bits(1)
		r.ue()
		r.ue()
		n := r.ue()
		if n > 255 {
			return false
		}
		for range n {
			r.ue()
		}
	case 2:
	default:
		return false
	}
	r.ue() // max_num_ref_frames
	r.bits(1)
	r.ue() // width
	r.ue() // height
	if r.bits(1) == 0 {
		r.bits(1)
	}
	r.bits(1)
	if r.bits(1) != 0 {
		for range 4 {
			r.ue()
		}
	} // cropping
	return r.bits(1) != 0 && !r.invalid
}
