package hostagent

import (
	"time"

	"xdesk/server/internal/stream"
)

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
	return stream.DecoderAccessUnitReady(data, hevc)
}
