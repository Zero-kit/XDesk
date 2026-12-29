package viewer

import (
	"log"
	"os"
	"sync"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"xdesk/server/internal/viewer/reassembly"
)

// Diagnostic counters live for one connection attempt. Keep a bounded history
// of gaps, not payloads. A non-RTX repair could also be an ordinary late original.
type recoveryStats struct {
	interceptor.NoOp
	mu      sync.Mutex
	streams map[uint32]*gapHistory
	recoveryCounts
}

type recoveryCounts struct {
	nack, requested, repeated, pli   uint64
	gaps, filled, rtx, late, expired uint64
	repairTime                       time.Duration
	wait                             time.Duration
}

type gapHistory struct {
	started bool
	high    uint16
	slots   [4096]gapSlot
}
type gapSlot struct {
	seq       uint16
	since     time.Time
	requested bool
}

func (r *recoveryStats) history(ssrc uint32) *gapHistory {
	if r.streams == nil {
		r.streams = make(map[uint32]*gapHistory)
	}
	if r.streams[ssrc] == nil {
		r.streams[ssrc] = new(gapHistory)
	}
	return r.streams[ssrc]
}

func (r *recoveryStats) NewInterceptor(string) (interceptor.Interceptor, error) { return r, nil }
func (r *recoveryStats) BindRTCPWriter(w interceptor.RTCPWriter) interceptor.RTCPWriter {
	return interceptor.RTCPWriterFunc(func(pkts []rtcp.Packet, attrs interceptor.Attributes) (int, error) {
		n, err := w.Write(pkts, attrs)
		if err == nil {
			r.mu.Lock()
			defer r.mu.Unlock()
			for _, pkt := range pkts {
				switch p := pkt.(type) {
				case *rtcp.PictureLossIndication:
					r.pli++
				case *rtcp.TransportLayerNack:
					r.nack++
					h := r.history(p.MediaSSRC)
					for _, pair := range p.Nacks {
						pair.Range(func(seq uint16) bool {
							slot := &h.slots[int(seq)%len(h.slots)]
							if slot.seq != seq {
								*slot = gapSlot{seq: seq}
							}
							if slot.requested {
								r.repeated++
							} else {
								r.requested++
								slot.requested = true
							}
							return true
						})
					}
				}
			}
		}
		return n, err
	})
}

func (r *recoveryStats) packet(ssrc uint32, seq uint16, now time.Time, discarded, rtx bool, wait time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.wait = wait
	h := r.history(ssrc)
	if !h.started {
		h.started = true
		h.high = seq
		return
	}
	if d := reassembly.SequenceDelta(seq, h.high); d > 0 {
		r.gaps += uint64(d - 1)
		for i := min(d-1, len(h.slots)-1); i > 0; i-- {
			missing := seq - uint16(i)
			slot := &h.slots[int(missing)%len(h.slots)]
			*slot = gapSlot{seq: missing, since: now, requested: slot.seq == missing && slot.requested}
		}
		h.slots[int(seq)%len(h.slots)] = gapSlot{seq: seq}
		h.high = seq
		return
	}
	slot := &h.slots[int(seq)%len(h.slots)]
	if slot.seq != seq || slot.since.IsZero() {
		return
	}
	if discarded {
		r.late++
	} else {
		r.filled++
		if rtx {
			r.rtx++
		}
		r.repairTime += now.Sub(slot.since)
	}
	slot.since = time.Time{}
}

func (r *recoveryStats) timeout() {
	r.mu.Lock()
	r.expired++
	r.mu.Unlock()
}

func (a *attempt) logRecovery(now time.Time) {
	count, total, dec := a.watch.stats(now)
	a.recovery.mu.Lock()
	r := a.recovery.recoveryCounts
	a.recovery.mu.Unlock()
	var filledPct float64
	if r.gaps > 0 {
		filledPct = 100 * float64(r.filled) / float64(r.gaps)
	}
	log.Printf("[recovery] viewer=%s nack=%d requested=%d repeats=%d pli=%d "+
		"gaps=%d filled=%d filled_pct=%.2f rtx_filled=%d late=%d gap_timeouts=%d "+
		"repair_total_ms=%d wait_ms=%d freezes=%d freeze_ms=%d "+
		"decode_p50_ms=%.1f decode_p95_ms=%.1f decode_p99_ms=%.1f",
		a.id, r.nack, r.requested, r.repeated, r.pli, r.gaps, r.filled, filledPct, r.rtx, r.late, r.expired,
		r.repairTime.Milliseconds(), r.wait.Milliseconds(), count, total.Milliseconds(),
		dec.P50Ms, dec.P95Ms, dec.P99Ms)
}

var traceRecovery = os.Getenv("XDESK_RECOVERY_STATS") == "1"
