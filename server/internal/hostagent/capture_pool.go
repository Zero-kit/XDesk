package hostagent

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

// Only share native MFT output. Audio, control messages, clocks and transport
// queues remain per peer. A different Agent never joins this pool.
type poolKey struct{}

// Some drivers support setting the initial media type but reject live
// ICodecAPI changes. Reopen only on an explicit lower cap, never for normal
// ABR fluctuations. Keep the last accepted rate for status on rejection.
func mustReconfigureMFT(ctx context.Context, current, requested int) bool {
	ceiling := controls(ctx).ceiling
	if ceiling == nil {
		return false
	}
	limit := ceiling()
	return limit > 0 && current > limit && requested > 0 && requested <= limit
}

type gpuProfile struct {
	display   uint32
	fps, kbps int
	hevc      bool
	hdr10     bool
	encoder   string
}
type gpuPool struct {
	mu     sync.Mutex
	groups map[gpuProfile]*gpuGroup
}
type gpuSample struct {
	sample media.Sample
	hevc   bool
}
type gpuSubscriber struct {
	frames  chan gpuSample
	states  chan captureState
	meter   *captureCounters
	ceiling func() int
	waiting bool
	retryAt time.Time
}
type gpuGroup struct {
	pool        *gpuPool
	key         gpuProfile
	cancel      context.CancelFunc
	done        chan struct{}
	refresh     chan struct{}
	bitrate     chan int
	meter       captureCounters
	members     map[*gpuSubscriber]bool
	state       captureState
	lastRequest time.Time
	hevc        atomic.Bool
	err         error
}
type nativeRun func(context.Context, SampleWriter, int, int) error

func (g *gpuGroup) PreferHEVC() bool      { return g.key.hevc }
func (g *gpuGroup) SetActiveCodec(v bool) { g.hevc.Store(v) }

const (
	gpuRefreshInterval = 300 * time.Millisecond
	gpuRefreshRetry    = 2 * time.Second
)

func (g *gpuGroup) requestLocked() {
	now := time.Now()
	if now.Sub(g.lastRequest) < gpuRefreshInterval {
		return
	}
	select {
	case g.refresh <- struct{}{}:
		g.lastRequest = now
		// One accepted request covers everyone currently waiting. A gap
		// during the throttle window remains eligible on the next sample.
		for sub := range g.members {
			if sub.waiting {
				sub.retryAt = now.Add(gpuRefreshRetry)
			}
		}
	default:
	}
}

// Avoid acquiring a peer's capture lock while holding the shared pool lock.
func (g *gpuGroup) ceiling() int {
	g.pool.mu.Lock()
	readers := make([]func() int, 0, len(g.members))
	for sub := range g.members {
		if sub.ceiling != nil {
			readers = append(readers, sub.ceiling)
		}
	}
	g.pool.mu.Unlock()
	limit := 0
	for _, read := range readers {
		if n := read(); n > 0 && (limit == 0 || n < limit) {
			limit = n
		}
	}
	return limit
}

// Keep the profile index in sync with hot updates. A caller that already
// owns the target profile keeps that entry if a driver rejects a change.
func (g *gpuGroup) reindexLocked(kbps int) {
	groups := g.pool.groups
	if groups[g.key] == g {
		delete(groups, g.key)
	}
	g.key.kbps = kbps
	if groups[g.key] == nil {
		groups[g.key] = g
	}
}

// Retune in place only when nobody else depends on the current rate. A
// shared subscriber moves to another group and waits for its own clean IDR.
func (g *gpuGroup) retune(kbps int) bool {
	p := g.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if kbps <= 0 || kbps == g.key.kbps {
		return true
	}
	select {
	case <-g.done:
		return true
	default:
	}
	key := g.key
	key.kbps = kbps
	if len(g.members) > 1 || p.groups[key] != nil {
		return false
	}
	g.reindexLocked(kbps)
	sendLatestBitrate(g.bitrate, kbps)
	return true
}

// A deferred surface resize owns the requested profile even on a driver
// that rejected the hot rate. Otherwise the old key could swallow a return
// to the original rate, or allow another peer to join the wrong group.
func (s captureState) poolBitrate() int {
	if s.TargetKbps > 0 {
		return s.TargetKbps
	}
	return s.Bitrate
}

func (g *gpuGroup) announce(state captureState) {
	g.pool.mu.Lock()
	defer g.pool.mu.Unlock()
	if len(g.members) == 0 {
		return
	}
	if rate := state.poolBitrate(); state.FPS > 0 && rate > 0 && rate != g.key.kbps {
		if len(g.bitrate) > 0 {
			// A newer target is queued behind this acknowledgement.
			return
		}
		g.reindexLocked(rate)
	}
	g.state = state
	for sub := range g.members {
		select {
		case <-sub.states:
		default:
		}
		sub.states <- state
	}
}

// MFT returns a newly owned immutable slice. Never block its thread on a
// network writer. After a dropped frame resume only on a full random access unit.
func (g *gpuGroup) WriteSample(s media.Sample) error {
	// Congestion before the fan-out is local encoder pressure. Only
	// subscriber queue loss provides feedback about a particular path.
	if traceRecovery && g.meter.overflows.Load() > 0 {
		log.Printf("[recovery] shared_mft_queue_overflows=%d", g.meter.overflows.Swap(0))
	}
	g.pool.mu.Lock()
	defer g.pool.mu.Unlock()
	fresh := g.meter.fresh.Swap(0)
	hevc := g.hevc.Load()
	checked, ready, needRefresh := false, false, false
	for sub := range g.members {
		sub.meter.supported.Store(true)
		sub.meter.fresh.Add(fresh)
		if sub.waiting || len(sub.frames) == cap(sub.frames) {
			if !checked {
				ready = decoderReady(s.Data, hevc)
				checked = true
			}
			if ready {
				// A clean IDR can supersede a full queue immediately.
				discardGPUBacklog(sub.frames)
			} else if sub.waiting {
				needRefresh = needRefresh || !time.Now().Before(sub.retryAt)
				continue
			}
		}
		select {
		case sub.frames <- gpuSample{s, hevc}:
			sub.waiting = false
		default:
			sub.waiting = true
			sub.retryAt = time.Time{}
			sub.meter.recordOverflow()
			needRefresh = true
		}
	}
	if needRefresh {
		g.requestLocked()
	}
	return nil
}

func (p *gpuPool) join(key gpuProfile, sub *gpuSubscriber, run nativeRun) *gpuGroup {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.groups == nil {
		p.groups = make(map[gpuProfile]*gpuGroup)
	}
	g := p.groups[key]
	sub.waiting = true
	if g == nil {
		// A new encoder always starts with a keyframe.
		sub.retryAt = time.Now().Add(gpuRefreshRetry)
		ctx, cancel := context.WithCancel(context.Background())
		g = &gpuGroup{
			pool: p, key: key, cancel: cancel, done: make(chan struct{}),
			refresh: make(chan struct{}, 1), bitrate: make(chan int, 1),
			members: map[*gpuSubscriber]bool{sub: true},
		}
		p.groups[key] = g
		ctx = context.WithValue(ctx, captureControlKey{}, captureControl{display: key.display, encoder: key.encoder, hdr10: key.hdr10, refresh: g.refresh, bitrate: g.bitrate, ceiling: g.ceiling})
		ctx = context.WithValue(ctx, captureCounterKey{}, &g.meter)
		ctx = context.WithValue(ctx, captureCallbackKey{}, g.announce)
		go func() {
			defer cancel()
			g.err = run(ctx, g, key.fps, key.kbps)
			p.mu.Lock()
			if p.groups[g.key] == g {
				delete(p.groups, g.key)
			}
			close(g.done)
			p.mu.Unlock()
		}()
	} else {
		if g.state.FPS > 0 && g.state.poolBitrate() == g.key.kbps {
			sub.states <- g.state
		}
		sub.retryAt = time.Time{}
		g.members[sub] = true
		g.requestLocked()
		log.Printf("[capture] shared MFT display=%d subscribers=%d", key.display, len(g.members))
	}
	return g
}
func (g *gpuGroup) leave(sub *gpuSubscriber) {
	p := g.pool
	p.mu.Lock()
	delete(g.members, sub)
	last := len(g.members) == 0
	if last {
		if p.groups[g.key] == g {
			delete(p.groups, g.key)
		}
		g.cancel()
	}
	p.mu.Unlock()
	if last {
		select {
		case <-g.done:
		case <-time.After(time.Second):
		}
	}
}
func (p *gpuPool) stream(ctx context.Context, w SampleWriter, fps, kbps int, run nativeRun) error {
	codec, _ := w.(CodecAwareSampleWriter)
	ctl := controls(ctx)
	key := gpuProfile{display: ctl.display, fps: fps, kbps: kbps, hevc: codec != nil && codec.PreferHEVC(), hdr10: ctl.hdr10, encoder: ctl.encoder}
	meter := captureMeter(ctx)
	defer meter.supported.Store(false)
	for ctx.Err() == nil {
		next, err := p.streamProfile(ctx, w, codec, key, run, meter)
		if next <= 0 {
			return err
		}
		key.kbps = next
	}
	return ctx.Err()
}

// Fresh queues prevent the old encoder's pending frames or notifications
// from leaking into the next profile after a subscriber changes groups.
func (p *gpuPool) streamProfile(ctx context.Context, w SampleWriter, codec CodecAwareSampleWriter, key gpuProfile, run nativeRun, meter *captureCounters) (int, error) {
	ctl := controls(ctx)
	sub := &gpuSubscriber{frames: make(chan gpuSample, 3), states: make(chan captureState, 1), meter: meter, ceiling: ctl.ceiling}
	g := p.join(key, sub, run)
	defer g.leave(sub)
	for {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-g.done:
			return 0, g.err
		case next, ok := <-ctl.bitrate:
			if !ok {
				ctl.bitrate = nil
				continue
			}
			if !g.retune(next) {
				return next, nil
			}
		case _, ok := <-ctl.refresh:
			if !ok {
				ctl.refresh = nil
				continue
			}
			p.mu.Lock()
			g.requestLocked()
			p.mu.Unlock()
		case state := <-sub.states:
			notifyCapture(ctx, state)
		case frame := <-sub.frames:
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			if codec != nil {
				setActiveVideo(codec, frame.hevc, key.hdr10)
			}
			if err := writeCapture(w, frame.sample, frameLatch(ctx)); err != nil {
				return 0, err
			}
		}
	}
}
