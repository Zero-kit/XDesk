package reassembly

import (
	"errors"
	"net"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"

	"xdesk/server/internal/viewer/decoder"
)

type Reader interface {
	ReadRTP() (*rtp.Packet, interceptor.Attributes, error)
	SetReadDeadline(time.Time) error
	HasRTX() bool
}

// A local deadline wakes the assembler without terminating the track. Pion
// checks its RTX queue only on entry to ReadRTP, so give a repair received
// during the blocking primary read a chance before declaring the gap lost.
func readVideoPacket(track Reader, armed bool) (*rtp.Packet, interceptor.Attributes, error) {
	for retry := false; ; retry = true {
		pkt, attrs, err := track.ReadRTP()
		if err == nil || !armed {
			return pkt, attrs, err
		}
		var timeout net.Error
		if !errors.As(err, &timeout) || !timeout.Timeout() {
			return nil, nil, err
		}
		if retry || !track.HasRTX() {
			return nil, nil, nil
		}
	}
}

const startupPLIRetry = 1500 * time.Millisecond

type videoFeedback struct {
	startup, nextPLI time.Time
	pending          bool
}

func (f *videoFeedback) deadline(reorder time.Time) time.Time {
	due := f.startup
	if f.pending && (due.IsZero() || f.nextPLI.Before(due)) {
		due = f.nextPLI
	}
	if !reorder.IsZero() && (due.IsZero() || reorder.Before(due)) {
		return reorder
	}
	return due
}

func (f *videoFeedback) request(now time.Time, needPLI bool, frames [][]byte, codec string) bool {
	if len(frames) != 0 {
		f.startup = time.Time{}
	}
	// Coalesce losses during the cooldown. A complete random access frame
	// arriving in the meantime makes the deferred PLI redundant.
	if needPLI {
		f.pending = true
	} else if f.pending {
		for _, frame := range frames {
			if decoder.Ready(frame, codec) {
				f.pending = false
				break
			}
		}
	}
	retryDue := !f.startup.IsZero() && !now.Before(f.startup)
	lossDue := f.pending && !now.Before(f.nextPLI)
	if !retryDue && !lossDue {
		return false
	}
	f.pending = false
	f.nextPLI = now.Add(350 * time.Millisecond)
	if !f.startup.IsZero() {
		f.startup = now.Add(startupPLIRetry)
	}
	return true
}

// Receiver owns the assembler, deadlines and PLI retries for one RTP track.
// Optional callbacks observe repairs and adjust the gap budget on the read loop.
type Receiver struct {
	Codec     string
	GapBudget func(time.Time) time.Duration
	OnTimeout func()
	OnPacket  func(seq uint16, now time.Time, discarded bool, attrs interceptor.Attributes, wait time.Duration)
}

type Batch struct {
	Bytes   int
	Dropped int64
	Refresh bool
	Frames  [][]byte
}

// Read serializes packet delivery, loss expiry and PLI feedback. An idle
// desktop blocks without a timer when no frame or repair is outstanding.
// Recheck active after every blocking read before updating the route.
func (r Receiver) Read(track Reader, active func() bool, deliver func(Batch)) {
	asm := New(r.Codec, 30*time.Millisecond)
	asm.OnTimeout = r.OnTimeout
	now := time.Now()
	feedback := videoFeedback{startup: now.Add(startupPLIRetry)}
	var armed, nextBudget time.Time

	for {
		deadline := feedback.deadline(asm.Deadline())
		// While a long frame is arriving, keep the existing earlier wakeup
		// and recheck progress there rather than resetting on each fragment.
		if deadline != armed && (deadline.IsZero() || !now.Before(armed) || deadline.Before(armed)) {
			if err := track.SetReadDeadline(deadline); err != nil {
				return
			}
			armed = deadline
		}
		pkt, attrs, err := readVideoPacket(track, !armed.IsZero())
		if err != nil || !active() {
			return
		}
		now = time.Now()
		before := asm.Dropped()
		var batch Batch
		var frames [][]byte
		var needPLI bool
		if pkt == nil {
			frames, needPLI = asm.DrainReady(now)
		} else {
			batch.Bytes = len(pkt.Payload)
			if r.GapBudget != nil && !now.Before(nextBudget) {
				asm.MaxWait = r.GapBudget(now)
				nextBudget = now.Add(100 * time.Millisecond)
			}
			if r.OnPacket != nil {
				r.OnPacket(pkt.SequenceNumber, now, asm.Discards(pkt), attrs, asm.MaxWait)
			}
			frames, needPLI = asm.Push(pkt, now)
		}
		batch.Dropped = asm.Dropped() - before
		batch.Refresh = feedback.request(now, needPLI, frames, r.Codec)
		batch.Frames = frames
		deliver(batch)
	}
}
