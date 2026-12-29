package encode

import (
	"strconv"
	"strings"
	"time"
)

// The long side is sufficient to detect a change of scale for a fixed
// source. Share the limits with the actual D3D and ScreenCaptureKit opens.
func LongLimit(kbps int, retina bool) int {
	switch {
	case kbps > 0 && kbps <= 3500:
		return 1280
	case kbps > 0 && kbps <= 6000:
		return 1920
	case retina && kbps > 0 && kbps <= 16000:
		return 2048
	case retina:
		return 2880
	default:
		return 0
	}
}

// A native encoder can retune immediately. Its surfaces must be recreated
// only if a different resolution tier persists. Share this state across the
// reopen so feedback around a tier boundary cannot keep stalling playback.
type ResizePlan struct {
	long, kbps int
	due, next  time.Time
}

func (p *ResizePlan) Update(now time.Time, srcLong, encodedLong, kbps int, retina bool) {
	long := LongLimit(kbps, retina)
	if long == 0 || srcLong < long {
		long = srcLong
	}
	long &^= 1
	// Even a driver that rejected hot retuning can accept a new media
	// type at the requested rate. Keep its old acknowledgement separate.
	p.kbps = kbps
	if long == encodedLong || long <= 0 || kbps <= 0 {
		p.long, p.due = 0, time.Time{}
	} else if long != p.long {
		p.long, p.due = long, now.Add(3*time.Second)
		if p.due.Before(p.next) {
			p.due = p.next
		}
	}
}

func (p *ResizePlan) Take(now time.Time) int {
	if p.due.IsZero() || now.Before(p.due) {
		return 0
	}
	next := p.kbps
	p.Resized(now)
	return next
}

func SupportsCLIBitrate(pipeline string) bool {
	return strings.HasPrefix(pipeline, "FFmpeg") || strings.HasPrefix(pipeline, "Wayland (")
}

// FFmpeg CLI processes have no live rate control. Coalesce successive
// reductions and wait longer on recovery so a short spike never causes a
// train of process launches. A lower explicit cap overrides the cooldown.
func cliRateDeadline(now, last time.Time, current, target, ceiling int) time.Time {
	if target <= 0 || current <= 0 || current == target {
		return time.Time{}
	}
	if ceiling > 0 && current > ceiling && target <= ceiling {
		return now
	}
	wait, cooldown := 2*time.Second, 10*time.Second
	if target > current {
		wait = 6 * time.Second
	} else if target*2 <= current {
		wait, cooldown = 500*time.Millisecond, 3*time.Second
	}
	if t := last.Add(cooldown); t.After(now.Add(wait)) {
		return t
	}
	return now.Add(wait)
}

// Preserve the earliest deadline for successive changes in one direction.
// Feedback can arrive faster than the debounce interval during recovery.
type CLIRetune struct {
	due     time.Time
	growing bool
}

func (r *CLIRetune) Update(now, last time.Time, current, target, ceiling int) bool {
	due := cliRateDeadline(now, last, current, target, ceiling)
	growing := target > current
	if !r.due.IsZero() && !due.IsZero() && growing == r.growing && !due.Before(r.due) {
		return false
	}
	r.due, r.growing = due, growing
	return true
}

// Keep the libx264 VBV at half a second across retunes, including the
// first IDR after a switch. Hardware encoders retain their driver presets.
func x264Buffer(kbps int) string {
	return strconv.Itoa(max(1, kbps/2)) + "k"
}

func RateArgs(args []string, kbps int) []string {
	out := append([]string(nil), args...)
	buf := strconv.Itoa(kbps*2) + "k"
	for i := 1; i < len(out); i++ {
		switch out[i-1] {
		case "-c:v":
			if out[i] == "libx264" {
				buf = x264Buffer(kbps)
			}
		case "-b:v", "-maxrate":
			out[i] = strconv.Itoa(kbps) + "k"
		case "-bufsize":
			out[i] = buf
		}
	}
	return out
}

// ScenePacing samples actual DDA desktop changes, excluding cursor-only
// notifications. A busy window restores motion immediately. Two quiet
// windows are needed before deferring a bandwidth-driven downscale.
type ScenePacing struct {
	since          time.Time
	changes, quiet int
}

func (s *ScenePacing) Observe(now time.Time, changed bool) {
	const window = 500 * time.Millisecond
	if s.since.IsZero() || now.Sub(s.since) >= 2*window {
		*s = ScenePacing{since: now}
	} else if now.Sub(s.since) >= window {
		if s.changes <= 5 {
			s.quiet = min(s.quiet+1, 2)
		}
		s.since, s.changes = now, 0
	}
	if changed {
		s.changes++
		if s.changes > 5 {
			s.quiet = 0
		}
	}
}

func (s *ScenePacing) Cadence(base time.Duration, encodedLong int, plan *ResizePlan) (time.Duration, bool) {
	if s.quiet < 2 || plan.long <= 0 || plan.long >= encodedLong || plan.due.IsZero() {
		return base, false
	}
	fps := 30
	if plan.kbps <= 3500 {
		fps = 20
	}
	return max(base, time.Second/time.Duration(fps)), true
}

// Resized restarts the cool-down after allocating new surfaces, even if
// the driver requested an immediate media-type change outside normal timing.
func (p *ResizePlan) Resized(now time.Time) { *p = ResizePlan{next: now.Add(12 * time.Second)} }
func (p *ResizePlan) ResetPending()         { *p = ResizePlan{next: p.next} }
func (p *ResizePlan) Deadline() time.Time   { return p.due }
func (r *CLIRetune) Deadline() time.Time    { return r.due }

func (r *CLIRetune) Growing() bool { return r.growing }
