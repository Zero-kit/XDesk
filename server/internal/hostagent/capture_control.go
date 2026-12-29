package hostagent

import (
	"context"
	"log"
	"sync"
	"time"

	"xdesk/server/internal/hostagent/adaptation"
	"xdesk/server/internal/hostagent/encode"
)

type captureControlKey struct{}
type captureControl struct {
	peer                *peerSession
	inputs              *heldInputs
	encoder             string // immutable per capture, including pooled encoders
	display             uint32
	refresh             <-chan struct{}
	bitrate             <-chan int
	ceiling             func() int
	abr                 *adaptation.Controller
	remoteCursor        bool
	cursorOverlay       bool
	chroma444           bool
	av1, autoAV1, hdr10 bool
}

func controls(ctx context.Context) captureControl {
	c, _ := ctx.Value(captureControlKey{}).(captureControl)
	return c
}

func (ps *peerSession) captureCeiling() int {
	ps.capLock.Lock()
	defer ps.capLock.Unlock()
	return ps.targetBitrateKbps
}

// Read both the current route cap and ABR target on every encoder open.
// An encoder can restart long after consuming a hot bitrate change.
func (c captureControl) openBitrate(fallback int) int {
	if c.ceiling != nil {
		if limit := c.ceiling(); limit > 0 {
			fallback = limit
		}
	}
	if c.abr != nil {
		if current := c.abr.Current(); current > 0 && (fallback <= 0 || current < fallback) {
			return current
		}
	}
	return fallback
}

func (ps *peerSession) requestKeyframe() {
	ps.capLock.Lock()
	defer ps.capLock.Unlock()
	if time.Since(ps.lastKey) < 300*time.Millisecond {
		return
	}
	select {
	case ps.keyframes <- struct{}{}:
		ps.lastKey = time.Now()
	default:
	}
}
func (ps *peerSession) mouseAbsolute(x, y float64) {
	if p := ps.portal.Load(); p != nil {
		p.send('A', x, y)
		return
	}
	ps.capLock.Lock()
	id := ps.activeDisplayID
	ps.capLock.Unlock()
	injectMouseOnDisplay(id, x, y)
}

const (
	ffmpegFrameActivity = 300 * time.Millisecond
	ffmpegKeyframeGrace = 300 * time.Millisecond
	ffmpegActiveWait    = 1400 * time.Millisecond
	ffmpegRepeatWait    = 350 * time.Millisecond
	ffmpegIdleWait      = 250 * time.Millisecond
	ffmpegRestartDelay  = 2 * time.Second
)

type ffmpegRefreshKey struct{}

type ffmpegFrameTimes struct {
	first, latest, keyframe time.Time
}

func (t ffmpegFrameTimes) refreshDeadline(request time.Time, restarted, repeated bool) time.Time {
	if t.first.IsZero() || (!t.keyframe.IsZero() && request.Sub(t.keyframe) <= ffmpegKeyframeGrace) {
		return time.Time{}
	}
	wait := ffmpegIdleWait
	if request.Sub(t.latest) <= ffmpegFrameActivity {
		wait = ffmpegActiveWait
		// A second request signals that the original loss is still
		// visible. Keep the cooldown, but don't wait for an entire GOP.
		if repeated {
			wait = ffmpegRepeatWait
		}
	}
	deadline := request.Add(wait)
	if restarted {
		if cooldown := t.first.Add(ffmpegRestartDelay); cooldown.After(deadline) {
			return cooldown
		}
	}
	return deadline
}

type ffmpegFrameObserver struct {
	output           *sync.Mutex
	ready, activate  chan struct{}
	mu               sync.Mutex
	times            ffmpegFrameTimes
	restartRequested time.Time
}

func (o *ffmpegFrameObserver) observe(keyframe bool) {
	o.mu.Lock()
	now := time.Now()
	if o.times.first.IsZero() {
		o.times.first = now
	}
	o.times.latest = now
	var restartedAt time.Time
	if keyframe {
		o.times.keyframe = now
		restartedAt = o.restartRequested
		o.restartRequested = time.Time{}
	}
	o.mu.Unlock()
	if !restartedAt.IsZero() {
		log.Printf("[capture] first decodable CLI keyframe after restart, %d ms from request", now.Sub(restartedAt).Milliseconds())
	}
}

func (o *ffmpegFrameObserver) snapshot() ffmpegFrameTimes {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.times
}

// CLI encoders cannot be asked for an IDR on demand. Give natural keyframes a
// chance, then reopen only the current candidate if it still owes a keyframe.
func refreshableFFmpeg(ctx context.Context, initial int, run cliLaunch) error {
	return refreshableCLI(ctx, initial, nil, run)
}

func waitForFFmpegUpdate(ctx context.Context, active *cliProcess, restartRequested time.Time) (time.Time, int, error) {
	restarted := !restartRequested.IsZero()
	frames := &active.frames
	current := active.kbps
	ctrl := controls(ctx)
	rates, requests := ctrl.bitrate, ctrl.refresh
	var retune encode.CLIRetune
	latestRate := current
	var rateTimer *time.Timer
	var rateTimeout <-chan time.Time
	scheduleRate := func(target int) {
		latestRate = target
		limit := 0
		if ctrl.ceiling != nil {
			limit = ctrl.ceiling()
		}
		if !retune.Update(time.Now(), restartRequested, current, target, limit) {
			return
		}
		deadline := retune.Deadline()
		if deadline.IsZero() {
			if rateTimer != nil {
				rateTimer.Stop()
			}
			rateTimeout = nil
			return
		}
		if rateTimer == nil {
			rateTimer = time.NewTimer(time.Until(deadline))
		} else {
			rateTimer.Reset(time.Until(deadline))
		}
		rateTimeout = rateTimer.C
	}
	// Re-evaluate the latest target after a failed or superseded preheat,
	// even if the sender does not issue another rate update.
	if target := ctrl.openBitrate(current); target != current {
		scheduleRate(target)
	}

	requestedAt := active.pendingRefresh
	active.pendingRefresh = time.Time{}
	var timer *time.Timer
	var timeout <-chan time.Time
	if !requestedAt.IsZero() {
		if due := frames.snapshot().refreshDeadline(requestedAt, restarted, active.refreshRetried); !due.IsZero() {
			timer = time.NewTimer(time.Until(due))
			timeout = timer.C
		}
	}
	defer func() {
		if rateTimer != nil {
			rateTimer.Stop()
		}
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-active.done:
			return time.Time{}, 0, active.err
		case <-ctx.Done():
			return time.Time{}, 0, ctx.Err()
		case target, ok := <-rates:
			if !ok {
				rates = nil
				continue
			}
			scheduleRate(target)
		case <-rateTimeout:
			rateTimeout = nil
			target := ctrl.openBitrate(latestRate)
			growing := retune.Growing()
			retune = encode.CLIRetune{}
			if target == current || target <= 0 {
				continue
			}
			// A rate change can race its notification. Never let an old
			// reduction deadline trigger an immediate jump in bandwidth.
			if growing != (target > current) {
				scheduleRate(target)
				continue
			}
			if timeout != nil {
				active.pendingRefresh = requestedAt
			}
			return time.Now(), target, nil
		case _, ok := <-requests:
			if !ok {
				requests = nil
				continue
			}
			snapshot := frames.snapshot()
			if timeout != nil && !snapshot.refreshDeadline(requestedAt, restarted, active.refreshRetried).IsZero() {
				if !active.refreshRetried {
					active.refreshRetried = true
					due := snapshot.refreshDeadline(requestedAt, restarted, true)
					timer.Reset(time.Until(due))
				}
				continue
			}
			active.refreshRetried = false
			requestedAt = time.Now()
			deadline := snapshot.refreshDeadline(requestedAt, restarted, active.refreshRetried)
			if deadline.IsZero() {
				if timeout != nil {
					timer.Stop()
					timeout = nil
				}
				continue
			}
			if timer == nil {
				timer = time.NewTimer(time.Until(deadline))
			} else {
				timer.Reset(time.Until(deadline))
			}
			timeout = timer.C
		case <-timeout:
			timeout = nil
			deadline := frames.snapshot().refreshDeadline(requestedAt, restarted, active.refreshRetried)
			if deadline.IsZero() {
				continue
			}
			if remaining := time.Until(deadline); remaining > 0 {
				// An idle source may have resumed since the request.
				timer.Reset(remaining)
				timeout = timer.C
				continue
			}
			select {
			case <-active.done:
				return time.Time{}, 0, active.err
			default:
			}
			log.Printf("[capture] refreshing CLI encoder after %d ms without a decodable keyframe", time.Since(requestedAt).Milliseconds())
			return requestedAt, 0, nil
		}
	}
}

// Normalize the selected monitor's logical position across the virtual
// desktop. Monitors to the left or above the primary have negative origins.
func absoluteAxis(v float64, offset, size, origin, total int) int32 {
	if total < 2 || size < 1 {
		return 0
	}
	pixel := float64(offset-origin) + min(1.0, max(0.0, v))*float64(size-1)
	return int32(min(65535.0, max(0.0, pixel*65535/float64(total-1))) + 0.5)
}
