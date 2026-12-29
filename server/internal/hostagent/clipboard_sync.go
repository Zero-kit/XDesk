package hostagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"xdesk/server/internal/stream"
)

// A closed channel invalidates every in-flight read for the previous mode,
// even if an off/on transition happened while the platform reader was busy.
func (ps *peerSession) setClipboardMode(mode string) {
	if mode != "text_only" && mode != "text_image" {
		mode = ""
	}
	ps.clipMu.Lock()
	defer ps.clipMu.Unlock()
	if ps.clipMode == mode {
		return
	}
	ps.clipMode = mode
	if ps.clipChanged != nil {
		close(ps.clipChanged)
		ps.clipChanged = nil
	}
	ps.lastClipHash, ps.lastClipImgHash = "", ""
}

func (ps *peerSession) clipboardSubscription() (string, <-chan struct{}) {
	ps.clipMu.Lock()
	defer ps.clipMu.Unlock()
	if ps.clipChanged == nil {
		ps.clipChanged = make(chan struct{})
	}
	return ps.clipMode, ps.clipChanged
}

type clipboardReader struct {
	revision func() uint64
	text     func() string
	image    func() ([]byte, bool)
}

func (a *Agent) runClipboardSyncLoop(ctx context.Context, ps *peerSession) {
	reader := clipboardReader{clipboardRevision, ReadClipboardText, ReadClipboardImagePNG}
	for ctx.Err() == nil {
		mode, changed := ps.clipboardSubscription()
		if mode == "" {
			// No timer, system clipboard access or subprocess when unsubscribed.
			select {
			case <-ctx.Done():
				return
			case <-changed:
				continue
			}
		}
		p := clipboardPoll{ps: ps, mode: mode, changed: changed}
		p.run(ctx, reader, clipboardEvents)
	}
}

func (p *clipboardPoll) run(ctx context.Context, reader clipboardReader, watch func(context.Context, string) <-chan struct{}) {
	watchCtx, stop := context.WithCancel(ctx)
	defer stop()
	events := watch(watchCtx, p.mode)
	p.sample(ctx, reader, true)
	if events == nil {
		p.poll(ctx, reader, 400*time.Millisecond)
		return
	}
	revision := uint64(1)
	p.revision = revision
	eventReader := reader
	eventReader.revision = func() uint64 { return revision }
	retry := time.NewTimer(time.Hour)
	retry.Stop()
	defer retry.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.changed:
			return
		case _, ok := <-events:
			if !ok {
				p.revision = 0
				p.poll(ctx, reader, 2*time.Second)
				return
			}
			revision++
		case <-retry.C:
		}
		p.sample(ctx, eventReader, false)
		if p.textRetries > 0 || p.imageRetries > 0 {
			retry.Reset(400 * time.Millisecond)
		} else {
			retry.Stop()
		}
	}
}

func (p *clipboardPoll) poll(ctx context.Context, reader clipboardReader, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.changed:
			return
		case <-tick.C:
			p.sample(ctx, reader, false)
		}
	}
}

type clipboardPoll struct {
	ps                        *peerSession
	mode                      string
	changed                   <-chan struct{}
	revision                  uint64
	ticks                     int
	textRetries, imageRetries uint8
}

func (p *clipboardPoll) valid(ctx context.Context) bool {
	select {
	case <-p.changed:
		return false
	default:
		return p.mode != "" && ctx.Err() == nil && !p.ps.standby.Load() && !p.ps.probing.Load()
	}
}

// A busy control queue can reject a packet mid-image. Resample the current
// clipboard on the next poll instead of retaining (or replaying) stale data.
// Bound retries so a stalled connection cannot cause continual PNG encoding.
func (p *clipboardPoll) publish(last *string, retries *uint8, hash string, send func() bool) {
	ps := p.ps
	ps.clipMu.Lock()
	previous, current := *last, p.changed == ps.clipChanged
	ps.clipMu.Unlock()
	if !current || hash == previous {
		*retries = 0
		return
	}
	if !send() {
		if *retries < 2 {
			(*retries)++
			return
		}
		*retries = 0
		// A new copy of the same data should be allowed to try again.
		// Without a revision counter the hash is the only change marker.
		if p.revision != 0 {
			return
		}
	}
	*retries = 0
	ps.clipMu.Lock()
	// Do not overwrite a newer inbound update or subscription.
	if p.changed == ps.clipChanged && *last == previous {
		*last = hash
	}
	ps.clipMu.Unlock()
}

func (p *clipboardPoll) sample(ctx context.Context, r clipboardReader, seed bool) {
	if !p.valid(ctx) {
		return
	}
	rev := r.revision()
	// With native change counters, connect without touching existing data.
	// Idle polls skip clipboard opens, PNG encoding and hashing entirely.
	changed := rev == 0 || rev != p.revision
	if rev != p.revision {
		p.textRetries, p.imageRetries = 0, 0
	}
	if rev != 0 && (seed || rev == p.revision && p.textRetries == 0 && p.imageRetries == 0) {
		p.revision = rev
		return
	}
	p.revision = rev
	ps := p.ps
	if changed || p.textRetries > 0 {
		if text := r.text(); text != "" && p.valid(ctx) {
			hash := sha256Hex(text)
			p.publish(&ps.lastClipHash, &p.textRetries, hash, func() bool {
				if seed {
					return true
				}
				data, _ := json.Marshal(map[string]string{"type": "clipboard.text", "text": text, "hash": hash})
				return p.valid(ctx) && ps.sendControl(ctx, data, false, false)
			})
		} else {
			p.textRetries = 0
		}
	}
	if !seed {
		p.ticks++
	}
	if p.mode != "text_image" || (!changed && p.imageRetries == 0) || (rev == 0 && p.ticks%3 != 0) || !p.valid(ctx) {
		return
	}
	png, ok := r.image()
	if !ok || len(png) == 0 || len(png) > clipboardImageMaxBytes || !p.valid(ctx) {
		p.imageRetries = 0
		return
	}
	sum := sha256.Sum256(png)
	hash := hex.EncodeToString(sum[:])
	p.publish(&ps.lastClipImgHash, &p.imageRetries, hash, func() bool {
		return seed || stream.SendClipboardImage(png, hash, func(data []byte) bool {
			return p.valid(ctx) && ps.sendControl(ctx, data, false, false)
		})
	})
}
