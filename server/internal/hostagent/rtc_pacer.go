package hostagent

import (
	"bytes"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
)

const (
	rtcQueueAge   = 65 * time.Millisecond
	rtcQueueLimit = 12
)

type rtcFrame struct {
	first       *atomic.Bool
	data        []byte
	at          time.Time
	key         bool
	headersOnly bool
}

// A pending frame hasn't consumed RTP sequence numbers yet. Dropping a stale
// dependency chain therefore won't trigger NACKs for packets we never sent.
type rtcVideoQueue struct {
	av1     bool
	keys    atomic.Uint64
	mu      sync.Mutex
	wake    chan struct{}
	frames  []rtcFrame
	waitKey bool
}

// Inspect only Annex-B headers. Encoders can send parameter sets separately
// from an IDR, so keep queued headers ahead of a bare recovery frame.
func rtcFrameKind(data []byte, hevc bool) (key, headersOnly bool) {
	for {
		i := bytes.Index(data, []byte{0, 0, 1})
		if i < 0 || i+3 >= len(data) {
			return false, headersOnly
		}
		data = data[i+3:]
		if hevc {
			t := (data[0] >> 1) & 63
			if t <= 31 {
				return t >= 16 && t <= 21, false
			}
			headersOnly = headersOnly || (t >= 32 && t <= 34)
		} else {
			t := data[0] & 31
			if t >= 1 && t <= 5 {
				return t == 5, false
			}
			headersOnly = headersOnly || t == 7 || t == 8
		}
	}
}

func (q *rtcVideoQueue) enqueueTracked(data []byte, hevc bool, first *atomic.Bool) {
	// Capture buffers can be reused as soon as WriteSample returns.
	var key, headersOnly bool
	if q.av1 {
		key = av1DecoderReady(data)
	} else {
		key, headersOnly = rtcFrameKind(data, hevc)
	}
	if key {
		q.keys.Add(1)
	}
	f := rtcFrame{first: first, at: time.Now(), key: key, headersOnly: headersOnly, data: data}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.push(f)
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *rtcVideoQueue) push(f rtcFrame) {
	if f.key {
		// Supersede all older pictures, retaining any adjacent parameter sets.
		i := len(q.frames)
		for i > 0 && q.frames[i-1].headersOnly {
			i--
		}
		clear(q.frames[:i])
		q.frames = q.frames[i:]
		q.waitKey = false
	} else if q.waitKey && !f.headersOnly {
		return
	} else if len(q.frames) >= rtcQueueLimit {
		q.frames = nil
		q.waitKey = true
		return
	}
	// A skipped picture needs no private copy. Only queued frames can
	// outlive the encoder's reusable buffer.
	f.data = bytes.Clone(f.data)
	q.frames = append(q.frames, f)
}

func (q *rtcVideoQueue) next(now time.Time) (rtcFrame, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.waitKey || len(q.frames) == 0 {
		return rtcFrame{}, q.waitKey
	}
	f := q.frames[0]
	if now.Sub(f.at) > rtcQueueAge && len(q.frames) > 1 {
		q.frames = nil
		q.waitKey = true
		return rtcFrame{}, true
	}
	q.frames[0] = rtcFrame{}
	if len(q.frames) == 1 {
		q.frames = q.frames[:0]
	} else {
		q.frames = q.frames[1:]
	}
	return f, false
}

func (q *rtcVideoQueue) writeFailed() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, f := range q.frames {
		if f.key {
			return
		}
	}

	q.frames = nil
	q.waitKey = true
}

// Allow short bursts at twice the encoder target, capped per frame so an
// oversized keyframe cannot monopolize the sender for hundreds of milliseconds.
func rtcPaceSpan(size, kbps int, key bool) time.Duration {
	if size <= 0 || kbps <= 0 {
		return 0
	}
	limit := 10 * time.Millisecond
	if key {
		limit = 20 * time.Millisecond
	}
	return min(limit, time.Duration(size)*4*time.Millisecond/time.Duration(kbps))
}

func (w *rtcWriter) sendPaced(packets []*rtp.Packet, span time.Duration, timer *time.Timer) (uint64, error) {
	var payloadBytes uint64
	start := time.Now()
	for i, pkt := range packets {
		if err := w.ctx.Err(); err != nil {
			return 0, err
		}
		// Absolute deadlines include time spent writing and timer overshoot.
		// MTU-sized packets are grouped into sub-millisecond bursts.
		due := span * time.Duration(i) / time.Duration(len(packets))
		if wait := due - time.Since(start); wait >= 750*time.Microsecond {
			timer.Reset(wait)
			select {
			case <-w.ctx.Done():
				return 0, w.ctx.Err()
			case <-timer.C:
			}
		}
		if err := w.WriteRTP(pkt); err != nil {
			return 0, err
		}
		payloadBytes += uint64(len(pkt.Payload))
	}
	return payloadBytes, nil
}

func (w *rtcWriter) paceLoop(ps *peerSession, congested func()) {
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	loggedErr := false
	var retry <-chan time.Time
	var retryDelay time.Duration
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-w.video.wake:
		case <-retry:
			retry = nil
		}
		for w.ctx.Err() == nil {
			frame, refresh := w.video.next(time.Now())
			if refresh {
				if retry == nil {
					// A slow encoder may take several retries to refresh. Count
					// this backlog once, and back off subsequent key requests.
					if retryDelay == 0 {
						congested()
						retryDelay = 500 * time.Millisecond
					}
					ps.requestKeyframe()
					retry = time.After(retryDelay)
					retryDelay = min(2*retryDelay, 4*time.Second)
				}
				break
			}
			if len(frame.data) == 0 {
				break
			}
			retry = nil
			retryDelay = 0
			w.packets.SkipSamples(w.clock.advance(frame.at))
			packets := w.packets.Packetize(frame.data, 0)
			if len(packets) == 0 {
				continue
			}
			span := rtcPaceSpan(len(frame.data), ps.abr.Current(), frame.key)
			payloadBytes, err := w.sendPaced(packets, span, timer)
			if err != nil {
				if w.ctx.Err() != nil {
					return
				}
				if !loggedErr {
					log.Printf("[rtc] WriteRTP failed (codec=%s): %v", w.codec, err)
					loggedErr = true
				}
				w.video.writeFailed()
				continue
			}
			ps.videoBytesSent.Add(payloadBytes)
			w.sent.Add(1)
			if frame.key {
				ps.keysSent.Add(1)
				if frame.first != nil {
					frame.first.Store(true)
				}
			}
		}
	}
}
