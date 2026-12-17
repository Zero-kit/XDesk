package hostagent

import "time"

func desktopDue(last, now time.Time, changed, force bool) bool {
	return changed || force || last.IsZero() || now.Sub(last) >= time.Second
}

func matchesVendor(pref string, vendor uint32) bool {
	switch pref {
	case "amf":
		return vendor == 0x1002
	case "nvenc":
		return vendor == 0x10de
	case "qsv":
		return vendor == 0x8086
	}
	return true
}

// Never announce a successful codec switch before the decoder can start.
func decoderReady(data []byte, hevc bool) bool {
	vps, sps, pps := !hevc, false, false
	for _, n := range SplitAnnexB(data) {
		if len(n) < 2 {
			continue
		}
		if hevc {
			switch (n[0] >> 1) & 63 {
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
			switch n[0] & 31 {
			case 7:
				sps = true
			case 8:
				pps = true
			case 5:
				return sps && pps
			}
		}
	}
	return false
}
