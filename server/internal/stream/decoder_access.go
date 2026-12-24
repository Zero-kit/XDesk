package stream

// DecoderAccessUnitReady identifies a random access frame that can be submitted
// after a transport switch without using decoder state from the old sender.
func DecoderAccessUnitReady(data []byte, hevc bool) bool {
	vps, sps, pps := !hevc, false, false
	ready := func(nalu []byte) bool {
		if len(nalu) < 2 {
			return false
		}
		if hevc {
			switch (nalu[0] >> 1) & 63 {
			case 32:
				vps = true
			case 33:
				sps = true
			case 34:
				pps = true
			case 19, 20, 21:
				return vps && sps && pps
			}
		} else {
			switch nalu[0] & 31 {
			case 7:
				sps = true
			case 8:
				pps = true
			case 5:
				return sps && pps
			}
		}
		return false
	}
	start := -1
	for i := 0; i+3 <= len(data); i++ {
		if data[i] != 0 || data[i+1] != 0 {
			continue
		}
		size := 3
		if data[i+2] != 1 {
			if i+3 >= len(data) || data[i+2] != 0 || data[i+3] != 1 {
				continue
			}
			size = 4
		}
		if start >= 0 && ready(data[start:i]) {
			return true
		}
		start = i + size
		i = start - 1
	}
	return start >= 0 && ready(data[start:])
}
