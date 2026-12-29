// Package reassembly joins RTP fragments and enforces a per-stream repair window.
package reassembly

import (
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"

	"xdesk/server/internal/stream"
)

func seqBefore(a, b uint16) bool {
	return int16(a-b) < 0
}

func SequenceDelta(a, b uint16) int {
	return int(int16(a - b))
}

type Assembler struct {
	OnTimeout           func()
	isHEVC              bool
	isAV1               bool
	MaxWait             time.Duration
	hasExpected         bool
	expectedSeq         uint16
	hasDroppedTS        bool
	droppedTS           uint32
	hasLastEmittedTS    bool
	lastEmittedTS       uint32
	scanStart, scanNext uint16
	scanning            bool
	waitingGap          bool
	waitSeq             uint16
	waitSince           time.Time
	lastProgress        time.Time
	pkts                map[uint16]*rtp.Packet
	arrived             map[uint16]time.Time
	droppedFrames       int64
}

func New(codec string, wait time.Duration) *Assembler {
	if wait <= 0 {
		wait = 30 * time.Millisecond
	}
	return &Assembler{
		isHEVC:  codec == "H.265",
		isAV1:   codec == "AV1",
		MaxWait: wait,
		pkts:    make(map[uint16]*rtp.Packet, 64),
		arrived: make(map[uint16]time.Time, 64),
	}
}

// Discards reports whether a packet is already late before Push advances the window.
func (a *Assembler) Discards(p *rtp.Packet) bool {
	return a.hasExpected && seqBefore(p.SequenceNumber, a.expectedSeq) || a.hasDroppedTS && p.Timestamp == a.droppedTS
}

func (a *Assembler) Dropped() int64 { return a.droppedFrames }
func (a *Assembler) Buffered() int  { return max(len(a.pkts), len(a.arrived)) }

func (a *Assembler) Push(pkt *rtp.Packet, now time.Time) (frames [][]byte, needPLI bool) {
	if pkt == nil || len(pkt.Payload) == 0 {
		return nil, false
	}
	if !a.hasExpected {
		a.expectedSeq = pkt.SequenceNumber
		a.hasExpected = true
	}
	if seqBefore(pkt.SequenceNumber, a.expectedSeq) {
		return nil, false
	}
	if a.hasDroppedTS && pkt.Timestamp == a.droppedTS {
		a.dropUntil(pkt.SequenceNumber + 1)
		return a.DrainReady(now)
	}
	// 32 MiB needs ~28k full-sized fragments. Stay below half the
	// sequence space so wraparound comparisons remain unambiguous.
	if SequenceDelta(pkt.SequenceNumber, a.expectedSeq) > 30000 {
		a.scanning = false
		a.waitingGap = false
		clear(a.pkts)
		clear(a.arrived)
		a.expectedSeq = pkt.SequenceNumber
		a.hasDroppedTS = false
		needPLI = true
	}

	// Retransmitting a fragment must not extend an outstanding repair window.
	if a.pkts[pkt.SequenceNumber] == nil {
		a.pkts[pkt.SequenceNumber] = pkt
		a.arrived[pkt.SequenceNumber] = now
		a.lastProgress = now
	}

	drained, pli := a.DrainReady(now)
	if pli {
		needPLI = true
	}
	return drained, needPLI
}

func (a *Assembler) DrainReady(now time.Time) (frames [][]byte, needPLI bool) {
	for len(a.pkts) > 0 {
		if startPkt, ok := a.pkts[a.expectedSeq]; ok {
			ts := startPkt.Timestamp
			cur := a.expectedSeq
			if a.scanning && a.scanStart == cur {
				cur = a.scanNext
			}
			a.scanning = false
			endSeq := a.expectedSeq
			foundMarker := false
			tsChanged := false
			var nextTSSeq uint16

			for {
				p, exists := a.pkts[cur]
				if !exists {
					break
				}
				if p.Timestamp != ts {
					tsChanged = true
					nextTSSeq = cur
					break
				}
				if p.Marker {
					endSeq = cur
					foundMarker = true
					break
				}
				cur++
			}

			if foundMarker {
				if frame := a.depacketizeRange(a.expectedSeq, endSeq); len(frame) > 0 {
					frames = append(frames, frame)
					a.lastEmittedTS = ts
					a.hasLastEmittedTS = true
					if a.hasDroppedTS && ts != a.droppedTS {
						a.hasDroppedTS = false
					}
				} else {
					a.droppedFrames++
					needPLI = true
				}
				a.expectedSeq = endSeq + 1
				continue
			}

			if tsChanged {
				a.droppedTS = ts
				a.hasDroppedTS = true
				a.dropUntil(nextTSSeq)
				a.droppedFrames++
				needPLI = true
				continue
			}

			// Contiguous up to `cur-1`, gap at `cur`.
			if !a.shouldSkipGap(cur, now) {
				a.scanning = true
				a.scanStart, a.scanNext = a.expectedSeq, cur
				break
			}
			a.skipBrokenFrame(ts)
			a.droppedFrames++
			needPLI = true
			continue
		}

		// Missing packet right at `a.expectedSeq`.
		if !a.shouldSkipGap(a.expectedSeq, now) {
			break
		}
		minSeq := a.lowestBufferedSeq()
		minPkt := a.pkts[minSeq]
		if a.hasLastEmittedTS && minPkt.Timestamp != a.lastEmittedTS &&
			(!a.hasDroppedTS || minPkt.Timestamp != a.droppedTS) &&
			a.isPartitionHead(minPkt.Payload) {
			a.expectedSeq = minSeq
			a.droppedFrames++
			needPLI = true
			continue
		}
		a.skipBrokenFrame(minPkt.Timestamp)
		a.droppedFrames++
		needPLI = true
	}
	if len(a.pkts) == 0 {
		a.waitingGap = false
	}
	return frames, needPLI
}

func (a *Assembler) isPartitionHead(payload []byte) bool {
	if a.isAV1 {
		return len(payload) >= 2 && payload[0]&0x80 == 0
	}
	if a.isHEVC {
		return (&codecs.H265Packet{}).IsPartitionHead(payload)
	}
	return (&codecs.H264Packet{}).IsPartitionHead(payload)
}

// The whole range is present before depacketization. Assemble FU-A (AVC)
// and FU (HEVC) directly into one owned buffer instead of growing a fragment
// buffer and then copying the complete NAL twice. No RTP storage escapes.
func (a *Assembler) depacketizeRange(startSeq, endSeq uint16) []byte {
	// Four bytes per packet cover the Annex-B prefixes on single NALs and
	// the reconstructed header on fragmented NALs. APs can expand further.
	size := 0
	for i := startSeq; ; i++ {
		size = min(stream.MaxVideoFrameSize, size+4+len(a.pkts[i].Payload))
		if i == endSeq {
			break
		}
	}
	frame := make([]byte, 0, size)
	var fu rtpFragment
	var av1 stream.AV1RTPAssembler
	ok := true
	for i := startSeq; ; i++ {
		pkt := a.pkts[i]
		delete(a.pkts, i)
		delete(a.arrived, i)
		if ok && a.isAV1 {
			frame, ok = av1.Append(frame, pkt.Payload, i == endSeq)
		} else if ok {
			frame, ok = fu.appendPacket(frame, pkt.Payload, a.isHEVC)
		}
		if i == endSeq {
			break
		}
	}
	if !ok || fu.open {
		return nil
	}
	return frame
}

type rtpFragment struct {
	open   bool
	header [2]byte
}

func (fu *rtpFragment) appendPacket(frame, payload []byte, hevc bool) ([]byte, bool) {
	if len(payload) == 0 || hevc && len(payload) < 2 {
		return nil, false
	}
	kind, headerSize, aggregate, fragment := payload[0]&31, 1, byte(24), byte(28)
	if hevc {
		kind, headerSize, aggregate, fragment = (payload[0]>>1)&63, 2, 48, 49
	}
	switch {
	case kind == fragment:
		if len(payload) <= headerSize+1 {
			return nil, false
		}
		flags := payload[headerSize]
		start, end := flags&0x80 != 0, flags&0x40 != 0
		// A lost first fragment, a nested start, or a changed NAL header
		// invalidates the frame. Never pass a partial slice to the decoder.
		if start == fu.open || start && end {
			return nil, false
		}
		header := [2]byte{payload[0]&0xe0 | flags&31, 0}
		if hevc {
			header = [2]byte{payload[0]&0x81 | (flags&63)<<1, payload[1]}
		}
		body := payload[headerSize+1:]
		if start {
			if len(frame)+4+headerSize > stream.MaxVideoFrameSize {
				return nil, false
			}
			frame = append(frame, 0, 0, 0, 1)
			frame = append(frame, header[:headerSize]...)
			fu.header = header
		} else if header != fu.header {
			return nil, false
		}
		if len(frame)+len(body) > stream.MaxVideoFrameSize {
			return nil, false
		}
		fu.open = !end
		return append(frame, body...), true
	case fu.open:
		return nil, false
	case kind == aggregate:
		// STAP-A and AP both use big-endian two-byte lengths.
		data := payload[headerSize:]
		if len(data) == 0 {
			return nil, false
		}
		for len(data) > 0 {
			if len(data) < 2 {
				return nil, false
			}
			n := int(data[0])<<8 | int(data[1])
			data = data[2:]
			if n < headerSize || n > len(data) || len(frame)+4+n > stream.MaxVideoFrameSize {
				return nil, false
			}
			frame = append(frame, 0, 0, 0, 1)
			frame = append(frame, data[:n]...)
			data = data[n:]
		}
		return frame, true
	case kind < aggregate && (hevc || kind != 0):
		if len(frame)+4+len(payload) > stream.MaxVideoFrameSize {
			return nil, false
		}
		frame = append(frame, 0, 0, 0, 1)
		return append(frame, payload...), true
	default:
		return nil, false
	}
}

// A complete frame never arms a timer. The last fragment may itself be
// missing, so an unfinished frame has an inactivity deadline even before
// a packet from the following frame establishes a sequence gap.
func (a *Assembler) Deadline() time.Time {
	if len(a.pkts) == 0 {
		return time.Time{}
	}
	return a.waitSince.Add(a.MaxWait)
}

func (a *Assembler) shouldSkipGap(gapSeq uint16, now time.Time) bool {
	// Push already bounds sequence distance. Use elapsed time, not the
	// number of fragments behind a gap: a large IDR on a fast LAN can
	// deliver thousands of them before the first retransmission arrives.
	after := len(a.pkts) - int(uint16(gapSeq-a.expectedSeq))
	if after == 0 {
		a.waitingGap = false
		// A repair can close the hole after the highest-sequence packet
		// arrived. Only fresh progress restarts this tail inactivity clock.
		a.waitSince = a.lastProgress
	} else if !a.waitingGap || a.waitSeq != gapSeq {
		// The earliest packet beyond a gap stays the same until it is
		// repaired. Avoid rescanning a large IDR on every new fragment.
		a.waitingGap, a.waitSeq, a.waitSince = true, gapSeq, now
		for seq, t := range a.arrived {
			if SequenceDelta(seq, gapSeq) > 0 && t.Before(a.waitSince) {
				a.waitSince = t
			}
		}
	}
	expired := now.Sub(a.waitSince) >= a.MaxWait
	if expired && a.OnTimeout != nil {
		a.OnTimeout()
	}
	return expired
}

func (a *Assembler) lowestBufferedSeq() uint16 {
	var best uint16
	first := true
	for seq := range a.pkts {
		if first || seqBefore(seq, best) {
			best = seq
			first = false
		}
	}
	return best
}

func (a *Assembler) skipBrokenFrame(brokenTS uint32) {
	a.droppedTS = brokenTS
	a.hasDroppedTS = true
	if len(a.pkts) == 0 {
		return
	}
	// The reorder window is smaller than half the sequence space. Find
	// the first frame boundary without allocating and sorting an entire IDR.
	last := a.expectedSeq
	var boundary uint16
	found := false
	for seq, p := range a.pkts {
		if seqBefore(last, seq) {
			last = seq
		}
		if p.Timestamp == brokenTS {
			if !p.Marker {
				continue
			}
			seq++
		}
		if !found || seqBefore(seq, boundary) {
			boundary, found = seq, true
		}
	}
	if !found {
		boundary = last + 1
	}
	a.dropUntil(boundary)
}

func (a *Assembler) dropUntil(newExpected uint16) {
	for seq := range a.pkts {
		if seqBefore(seq, newExpected) {
			delete(a.pkts, seq)
			delete(a.arrived, seq)
		}
	}
	a.scanning = false
	a.waitingGap = false
	a.expectedSeq = newExpected
}
