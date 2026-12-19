package hostagent

import (
	"context"
	"time"
)

type captureControlKey struct{}
type captureControl struct {
	display      uint32
	refresh      <-chan struct{}
	bitrate      <-chan int
	remoteCursor bool
	chroma444    bool
}

func controls(ctx context.Context) captureControl {
	c, _ := ctx.Value(captureControlKey{}).(captureControl)
	return c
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
	ps.capLock.Lock()
	id := ps.activeDisplayID
	ps.capLock.Unlock()
	injectMouseOnDisplay(id, x, y)
}

type refreshStartedKey struct{}

// The CLI has no runtime IDR control. Reopen only the active candidate to
// obtain a fresh random-access frame even while ddagrab has no new pixels.
func refreshableFFmpeg(ctx context.Context, run func(context.Context) error) error {
	ch := controls(ctx).refresh
	if ch == nil {
		return run(ctx)
	}
	for ctx.Err() == nil {
		child, cancel := context.WithCancel(ctx)
		started := make(chan struct{})
		child = context.WithValue(child, refreshStartedKey{}, started)
		done := make(chan error, 1)
		go func() { done <- run(child) }()
		restart := false
		for !restart {
			select {
			case err := <-done:
				cancel()
				return err
			case <-ctx.Done():
				cancel()
				<-done
				return ctx.Err()
			case <-ch:
				select {
				case <-started:
					restart = true
				default:
				} // first IDR already pending
			}
		}
		cancel()
		<-done
	}
	return ctx.Err()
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
