package hostagent

import (
	"strings"
	"sync"
	"time"
)

// Only remember startup failures. Session shutdown, display changes and
// interruptions after the first frame are not capability checks. Limit
// entries and expire them because an encoder can be temporarily busy.
type probeFailures struct {
	mu    sync.Mutex
	until map[string]time.Time
}

const autoAV1StartTimeout = 1200 * time.Millisecond

var failedAV1 probeFailures

func (f *probeFailures) skip(key string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return now.Before(f.until[key])
}

func (f *probeFailures) remember(key string, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.until == nil {
		f.until = make(map[string]time.Time)
	}
	if len(f.until) >= 64 {
		for k, t := range f.until {
			if !now.Before(t) {
				delete(f.until, k)
			}
		}
		if len(f.until) >= 64 {
			for k := range f.until {
				delete(f.until, k)
				break
			}
		}
	}
	f.until[key] = now.Add(90 * time.Second)
}

// Auto should never spend the first-frame budget trying other GPU vendors
// or CPU download/upload paths. Explicit AV1 keeps the full candidate list.
func fastAV1Candidate(name, preference string, vendor uint32) bool {
	if strings.Contains(name, "hwdownload") {
		return false
	}
	switch preference {
	case "amf", "nvenc", "qsv":
		return strings.HasSuffix(name, "_"+preference)
	}
	for _, pref := range []string{"amf", "nvenc", "qsv"} {
		if matchesVendor(pref, vendor) {
			return strings.HasSuffix(name, "_"+pref)
		}
	}
	return false
}
