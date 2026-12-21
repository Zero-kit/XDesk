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
type gpuProfile struct {
	display   uint32
	fps, kbps int
	hevc      bool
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
	waiting bool
	retryAt time.Time
}
type gpuGroup struct {
	pool        *gpuPool
	key         gpuProfile
	cancel      context.CancelFunc
	done        chan struct{}
	refresh     chan struct{}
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

func (g *gpuGroup) requestLocked() {
	if time.Since(g.lastRequest) < 300*time.Millisecond {
		return
	}
	select {
	case g.refresh <- struct{}{}:
		g.lastRequest = time.Now()
	default:
	}
}
func (g *gpuGroup) announce(state captureState) {
	g.pool.mu.Lock()
	defer g.pool.mu.Unlock()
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
	g.pool.mu.Lock()
	defer g.pool.mu.Unlock()
	fresh := g.meter.fresh.Swap(0)
	hevc := g.hevc.Load()
	checked, ready := false, false
	for sub := range g.members {
		sub.meter.supported.Store(true)
		sub.meter.fresh.Add(fresh)
		if sub.waiting {
			if !checked {
				ready = decoderReady(s.Data, hevc)
				checked = true
			}
			if !ready {
				if time.Now().After(sub.retryAt) {
					g.requestLocked()
					sub.retryAt = time.Now().Add(2 * time.Second)
				}
				continue
			}
		}
		select {
		case sub.frames <- gpuSample{s, hevc}:
			sub.waiting = false
		default:
			sub.waiting = true
			g.requestLocked()
		}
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
	if g == nil {
		ctx, cancel := context.WithCancel(context.Background())
		g = &gpuGroup{pool: p, key: key, cancel: cancel, done: make(chan struct{}), refresh: make(chan struct{}, 1), members: make(map[*gpuSubscriber]bool)}
		p.groups[key] = g
		ctx = context.WithValue(ctx, captureControlKey{}, captureControl{display: key.display, refresh: g.refresh})
		ctx = context.WithValue(ctx, captureCounterKey{}, &g.meter)
		ctx = context.WithValue(ctx, captureCallbackKey{}, g.announce)
		go func() {
			defer cancel()
			g.err = run(ctx, g, key.fps, key.kbps)
			p.mu.Lock()
			if p.groups[key] == g {
				delete(p.groups, key)
			}
			close(g.done)
			p.mu.Unlock()
		}()
	} else {
		if g.state.FPS > 0 {
			sub.states <- g.state
		}
		g.requestLocked()
		log.Printf("[capture] shared MFT display=%d subscribers=%d", key.display, len(g.members)+1)
	}
	sub.waiting = true
	sub.retryAt = time.Now().Add(2 * time.Second)
	g.members[sub] = true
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
	key := gpuProfile{ctl.display, fps, kbps, codec != nil && codec.PreferHEVC()}
	sub := &gpuSubscriber{frames: make(chan gpuSample, 3), states: make(chan captureState, 1), meter: captureMeter(ctx)}
	g := p.join(key, sub, run)
	defer g.leave(sub)
	defer sub.meter.supported.Store(false)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-g.done:
			return g.err
		case <-ctl.refresh:
			p.mu.Lock()
			g.requestLocked()
			p.mu.Unlock()
		case state := <-sub.states:
			notifyCapture(ctx, state)
		case frame := <-sub.frames:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if codec != nil {
				codec.SetActiveCodec(frame.hevc)
			}
			if err := writeCapture(w, frame.sample, frameLatch(ctx)); err != nil {
				return err
			}
		}
	}
}
