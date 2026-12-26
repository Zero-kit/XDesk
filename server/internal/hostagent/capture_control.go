package hostagent

import (
	"context"
	"log"
	"sync"
	"time"
)

type captureControlKey struct{}
type captureControl struct {
	peer          *peerSession
	inputs        *heldInputs
	display       uint32
	refresh       <-chan struct{}
	bitrate       <-chan int
	ceiling       func() int
	abr           *hostABR
	remoteCursor  bool
	cursorOverlay bool
	chroma444     bool
	av1, hdr10    bool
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
	ffmpegIdleWait      = 250 * time.Millisecond
	ffmpegRestartDelay  = 2 * time.Second
)

type ffmpegRefreshKey struct{}

type ffmpegFrameTimes struct {
	first, latest, keyframe time.Time
}

func (t ffmpegFrameTimes) refreshDeadline(request time.Time, restarted bool) time.Time {
	if t.first.IsZero() || (!t.keyframe.IsZero() && request.Sub(t.keyframe) <= ffmpegKeyframeGrace) {
		return time.Time{}
	}
	wait := ffmpegIdleWait
	if request.Sub(t.latest) <= ffmpegFrameActivity {
		wait = ffmpegActiveWait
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
func refreshableFFmpeg(ctx context.Context, run func(context.Context) error) error {
	ch := controls(ctx).refresh
	if ch == nil {
		return run(ctx)
	}
	var restartRequested time.Time
	for ctx.Err() == nil {
		requestedAt, err := waitForFFmpegKeyframe(ctx, ch, restartRequested, run)
		if requestedAt.IsZero() {
			return err
		}
		restartRequested = requestedAt
		// There is at most one queued request per peer. Requests that arrived
		// while shutting down belong to the generation that just stopped.
		select {
		case <-ch:
		default:
		}
	}
	return ctx.Err()
}

func waitForFFmpegKeyframe(ctx context.Context, requests <-chan struct{}, restartRequested time.Time, run func(context.Context) error) (time.Time, error) {
	restarted := !restartRequested.IsZero()
	frames := &ffmpegFrameObserver{restartRequested: restartRequested}
	child, cancel := context.WithCancel(context.WithValue(ctx, ffmpegRefreshKey{}, frames))
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(child) }()

	var requestedAt time.Time
	var timer *time.Timer
	var timeout <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case err := <-done:
			return time.Time{}, err
		case <-ctx.Done():
			cancel()
			<-done
			return time.Time{}, ctx.Err()
		case _, ok := <-requests:
			if !ok {
				requests = nil
				continue
			}
			snapshot := frames.snapshot()
			if timeout != nil && !snapshot.refreshDeadline(requestedAt, restarted).IsZero() {
				continue // A request already has a deadline.
			}
			requestedAt = time.Now()
			deadline := snapshot.refreshDeadline(requestedAt, restarted)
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
			deadline := frames.snapshot().refreshDeadline(requestedAt, restarted)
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
			case err := <-done:
				return time.Time{}, err
			default:
			}
			log.Printf("[capture] restarting CLI encoder after %d ms without a decodable keyframe", time.Since(requestedAt).Milliseconds())
			cancel()
			<-done
			return requestedAt, nil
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
