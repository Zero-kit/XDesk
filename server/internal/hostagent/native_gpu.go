package hostagent

import (
	"os"
	"strconv"
	"time"

	"xdesk/server/internal/stream"
)

func nativeGOPSeconds(baselineDefault int) int {
	if raw := os.Getenv("XDESK_GOP_SECONDS"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 60 {
			return n
		}
	}
	if baselineRecovery {
		return max(1, baselineDefault)
	}
	return 10
}

func nativeGOPFrames(fps, baselineDefault int) uint32 {
	if fps <= 0 {
		fps = 60
	}
	return uint32(max(15, fps*nativeGOPSeconds(baselineDefault)))
}

func desktopDue(last, now time.Time, changed, force bool) bool {
	return changed || force || last.IsZero() || now.Sub(last) >= time.Second
}

const desktopSettleDelay = 350 * time.Millisecond

type desktopSettleTracker struct {
	hadMotion  bool
	lastMotion time.Time
}

func (t *desktopSettleTracker) due(lastSent, now time.Time, changed, force bool) bool {
	if changed {
		t.hadMotion = true
		t.lastMotion = now
		return true
	}
	if force || lastSent.IsZero() {
		t.hadMotion = false
		return true
	}
	if t.hadMotion && now.Sub(t.lastMotion) >= desktopSettleDelay {
		t.hadMotion = false
		return true
	}
	return now.Sub(lastSent) >= time.Second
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
