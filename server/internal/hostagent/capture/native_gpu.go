package capture

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"xdesk/server/internal/stream"
)

var errDXGIFirstFrame = errors.New("DXGI first desktop frame unavailable")

// On AMD AVC, leaving the mode unset can generate filler at twice the
// requested per-frame budget. Select the mode before writing mean/peak.
func selectMFTRateMode(vendor uint32, h264 bool, set func(uint32) bool) string {
	if vendor != 0x1002 || !h264 {
		return ""
	}
	const (
		cbr                = 0 // eAVEncCommonRateControlMode_CBR
		peakConstrainedVBR = 1 // eAVEncCommonRateControlMode_PeakConstrainedVBR
	)
	if set(peakConstrainedVBR) {
		return "peak-constrained VBR"
	}
	if set(cbr) {
		return "CBR"
	}
	return "driver default"
}

// All encoder candidates share the same duplication object. Reopen the
// source once for a slow display wake, then let the normal fallback run.
func retryNativeGPU(err error, failures int, otherRetry bool) bool {
	if errors.Is(err, errDXGIFirstFrame) {
		return failures == 1
	}
	return otherRetry && failures < 4
}

// A transform with input credit can be waiting on DXGI before its first
// submission. Once output has started, an idle desktop may stay quiet.
func mftWatchdog(elapsed time.Duration, first bool, ready, pending, acquireTimeouts int) error {
	if elapsed <= 3*time.Second || (!first && ready > 0 && pending == 0) {
		return nil
	}
	if first && ready > 0 && pending == 0 && acquireTimeouts > 0 {
		return fmt.Errorf("%w (AcquireNextFrame timeouts=%d, input credits=%d, submitted=0)", errDXGIFirstFrame, acquireTimeouts, ready)
	}
	return fmt.Errorf("hardware MFT stalled (input credits=%d, outstanding=%d)", ready, pending)
}

func nativeGOPSeconds(baselineDefault int) int {
	if raw := os.Getenv("XDESK_GOP_SECONDS"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 60 {
			return n
		}
	}
	if BaselineRecovery {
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

// Never announce a successful codec switch before the decoder can start.
func decoderReady(data []byte, hevc bool) bool {
	return stream.DecoderAccessUnitReady(data, hevc)
}
