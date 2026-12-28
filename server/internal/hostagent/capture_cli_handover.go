package hostagent

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

// Bound speculative work across all viewers, regardless of encoder type.
// Only independently reopenable sources may opt in. For single-consumer
// sources (e.g. portal streams), retune in place or use a serial reopen.
var cliWarmBusy atomic.Bool

const cliWarmBudget = 800 * time.Millisecond

// A nil policy disables overlap. Admission may sample resource headroom
// while the original process continues writing. Recheck volatile source
// identity only once the new keyframe is ready, never on the frame hot path.
type cliWarmPolicy struct {
	admit    func(context.Context) bool
	validate func() bool
}

type cliProcess struct {
	kbps           int
	refreshRetried bool
	pendingRefresh time.Time // owned by waitForFFmpegUpdate, survives failed warmup
	frames         ffmpegFrameObserver
	cancel         context.CancelFunc
	done           chan struct{}
	err            error
}

type cliLaunch func(context.Context, int) error

func launchCLI(ctx context.Context, kbps int, restart time.Time, output *sync.Mutex, warm bool, run cliLaunch) *cliProcess {
	p := &cliProcess{kbps: kbps, done: make(chan struct{})}
	p.frames.restartRequested = restart
	p.frames.output = output
	if warm {
		p.frames.ready = make(chan struct{})
		p.frames.activate = make(chan struct{})
	}
	child, cancel := context.WithCancel(context.WithValue(ctx, ffmpegRefreshKey{}, &p.frames))
	p.cancel = cancel
	go func() {
		p.err = run(child, kbps)
		close(p.done)
	}()
	return p
}

func (p *cliProcess) stop() {
	p.cancel()
	<-p.done
}

type cliOutput struct {
	ctx     context.Context
	frames  *ffmpegFrameObserver
	codec   string
	track   SampleWriter
	started bool
}

// No frame queue or packet copies. The first complete random access unit
// stays on the reader stack until the old writer is fenced off. Hold the
// output lock through both the write and the encoder acknowledgement.
func (w *cliOutput) WriteSample(sample media.Sample) error {
	f := w.frames
	if !w.started && f.ready != nil {
		if !cliDecoderReady(sample.Data, w.codec) {
			return nil
		}
		close(f.ready)
		select {
		case <-w.ctx.Done():
			return w.ctx.Err()
		case <-f.activate:
		}
	}
	w.started = true
	f.output.Lock()
	defer f.output.Unlock()
	if err := w.ctx.Err(); err != nil {
		return err
	}
	return w.track.WriteSample(sample)
}

func cliDecoderReady(data []byte, codec string) bool {
	if codec == codecAV1 {
		return av1DecoderReady(data)
	}
	return decoderReady(data, codec == codecHEVC)
}

// Keep the old writer active until the candidate has an independently
// decodable frame. A failed speculative launch must not poison the codec's
// capability cache or terminate a working stream.
func (p *cliProcess) warmReplacement(ctx context.Context, target int, policy *cliWarmPolicy, run cliLaunch) (*cliProcess, bool) {
	if !cliWarmBusy.CompareAndSwap(false, true) {
		return nil, false
	}
	defer cliWarmBusy.Store(false)
	// Admission can span a CPU sampling window. A route transition, ABR
	// update or cancellation during that wait must not open another session.
	if ctx.Err() != nil || !canWarmCLI(ctx) || controls(ctx).openBitrate(target) != target {
		return nil, false
	}
	started := time.Now()
	budget, requested := cliWarmBudget, started
	refreshOnly := target == p.kbps && !p.pendingRefresh.IsZero()
	if refreshOnly {
		budget, requested = ffmpegRepeatWait, p.pendingRefresh
	}
	next := launchCLI(ctx, target, requested, p.frames.output, true, run)
	timer := time.NewTimer(budget)
	defer timer.Stop()
	failed := false
	select {
	case <-ctx.Done():
	case <-p.done:
	case <-next.done:
		failed = true
	case <-timer.C:
		failed = true
	case <-next.frames.ready:
		if refreshOnly && !p.frames.snapshot().keyframe.Before(requested) {
			break // natural IDR arrived while the replacement was opening
		}
		if (policy.validate == nil || policy.validate()) && ctx.Err() == nil &&
			time.Since(started) <= budget && controls(ctx).openBitrate(target) == target && canWarmCLI(ctx) {
			warmup := time.Since(started)
			p.cancel()
			close(next.frames.activate)
			// Do not delay new frames on the old process cleanup.
			<-p.done
			log.Printf("[capture] switched CLI encoder from %d to %d kbps after %d ms warmup", p.kbps, target, warmup.Milliseconds())
			return next, false
		}
	}
	next.stop()
	return nil, failed
}

func canWarmCLI(ctx context.Context) bool {
	ctrl := controls(ctx)
	if ctrl.peer != nil && (ctrl.peer.probing.Load() || ctrl.peer.standby.Load()) {
		return false
	}
	// Never add a second workload to an already overloaded encoder.
	meter, _ := ctx.Value(captureCounterKey{}).(*captureCounters)
	return meter == nil || !meter.recentAV1Pressure(time.Now())
}

func refreshableCLI(ctx context.Context, initial int, policy *cliWarmPolicy, run cliLaunch) error {
	ctrl := controls(ctx)
	if ctrl.refresh == nil && ctrl.bitrate == nil {
		return run(ctx, ctrl.openBitrate(initial))
	}
	var output *sync.Mutex
	if policy != nil {
		output = new(sync.Mutex)
	}
	var last, retryWarmAfter time.Time
	active := launchCLI(ctx, ctrl.openBitrate(initial), last, output, false, run)
	defer func() { active.stop() }()
	for ctx.Err() == nil {
		requested, rate, err := waitForFFmpegUpdate(ctx, active, last)
		if requested.IsZero() {
			return err
		}
		if rate == 0 {
			// Preserve the refresh across a rejected speculative open.
			// A concurrent bitrate change can use this same keyframe.
			active.pendingRefresh = requested
			rate = ctrl.openBitrate(active.kbps)
		}
		warm := policy != nil && time.Now().After(retryWarmAfter) &&
			!active.frames.snapshot().first.IsZero() && canWarmCLI(ctx)
		if warm && policy.admit != nil {
			warm = policy.admit(ctx)
			if ctx.Err() != nil || ctrl.openBitrate(rate) != rate {
				continue
			}
		}
		if rate == active.kbps && !active.frames.snapshot().keyframe.Before(requested) {
			active.pendingRefresh = time.Time{}
			continue
		}
		if warm {
			next, failed := active.warmReplacement(ctx, rate, policy, run)
			if next != nil {
				last = time.Now()
				active = next
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Failed probes do not count as a successful retune. Reapply
			// normal debounce instead of delaying a reduction by another
			// full restart cooldown. Hard caps remain immediate.
			retryWarmAfter = time.Now().Add(cliWarmBudget)
			if failed {
				retryWarmAfter = time.Now().Add(45 * time.Second)
				log.Printf("[capture] parallel CLI retune unavailable, retaining live encoder")
			}
			continue
		}
		last = time.Now()
		active.stop()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Retire at most one IDR request belonging to the old generation.
		select {
		case <-ctrl.refresh:
		default:
		}
		active = launchCLI(ctx, ctrl.openBitrate(initial), requested, output, false, run)
	}
	return ctx.Err()
}
