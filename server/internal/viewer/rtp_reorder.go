package viewer

import (
	"sort"
	"time"
	"xdesk/server/internal/stream"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
)

func seqBefore(a, b uint16) bool {
	return int16(a-b) < 0
}

func seqDiff(a, b uint16) int {
	return int(int16(a - b))
}

type rtpFrameAssembler struct {
	stats               *recoveryStats
	isHEVC              bool
	maxWait             time.Duration
	hasExpected         bool
	expectedSeq         uint16
	hasDroppedTS        bool
	droppedTS           uint32
	hasLastEmittedTS    bool
	lastEmittedTS       uint32
	scanStart, scanNext uint16
	scanning            bool
	pkts                map[uint16]*rtp.Packet
	arrived             map[uint16]time.Time
	droppedFrames       int64
}

func newRTPFrameAssembler(isHEVC bool, maxWait time.Duration) *rtpFrameAssembler {
	if maxWait <= 0 {
		maxWait = 30 * time.Millisecond
	}
	return &rtpFrameAssembler{
		isHEVC:  isHEVC,
		maxWait: maxWait,
		pkts:    make(map[uint16]*rtp.Packet, 64),
		arrived: make(map[uint16]time.Time, 64),
	}
}

func (a *rtpFrameAssembler) Push(pkt *rtp.Packet, now time.Time) (frames [][]byte, needPLI bool) {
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
		if !seqBefore(pkt.SequenceNumber, a.expectedSeq) {
			a.expectedSeq = pkt.SequenceNumber + 1
		}
		return nil, false
	}
	// 32 MiB needs ~28k full-sized fragments. Stay below half the
	// sequence space so wraparound comparisons remain unambiguous.
	if seqDiff(pkt.SequenceNumber, a.expectedSeq) > 30000 {
		a.scanning = false
		clear(a.pkts)
		clear(a.arrived)
		a.expectedSeq = pkt.SequenceNumber
		a.hasDroppedTS = false
		needPLI = true
	}

	a.pkts[pkt.SequenceNumber] = pkt
	a.arrived[pkt.SequenceNumber] = now

	drained, pli := a.drainReady(now)
	if pli {
		needPLI = true
	}
	return drained, needPLI
}

func (a *rtpFrameAssembler) drainReady(now time.Time) (frames [][]byte, needPLI bool) {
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
			if len(a.pkts) == int(uint16(cur-a.expectedSeq)) || !a.shouldSkipGap(cur, now) {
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
	return frames, needPLI
}

func (a *rtpFrameAssembler) isPartitionHead(payload []byte) bool {
	if a.isHEVC {
		return (&codecs.H265Packet{}).IsPartitionHead(payload)
	}
	return (&codecs.H264Packet{}).IsPartitionHead(payload)
}

// depacketizeH265 converts an RFC 7798 H.265 RTP payload (Single NAL, AP type 48, or FU type 49)
// into Annex-B NAL unit bytes, accumulating FU fragments in fuBuf until the E bit is set.
func depacketizeH265(payload []byte, fuBuf *[]byte) ([]byte, error) {
	if len(payload) < 2 {
		return nil, nil
	}
	nalType := (payload[0] >> 1) & 0x3F
	switch {
	case nalType <= 47:
		// Single NAL unit packet
		*fuBuf = (*fuBuf)[:0]
		out := make([]byte, 4+len(payload))
		out[3] = 1
		copy(out[4:], payload)
		return out, nil
	case nalType == 48:
		// Aggregation Packet (AP): [2-byte PayloadHdr] followed by repeated [2-byte NALU size][NALU]
		*fuBuf = (*fuBuf)[:0]
		var out []byte
		off := 2
		for off+2 <= len(payload) {
			sz := int(payload[off])<<8 | int(payload[off+1])
			off += 2
			if sz <= 0 || off+sz > len(payload) {
				break
			}
			out = append(out, 0, 0, 0, 1)
			out = append(out, payload[off:off+sz]...)
			off += sz
		}
		return out, nil
	case nalType == 49:
		// Fragmentation Unit (FU): [2-byte PayloadHdr][1-byte FU header: S|E|FuType][FU payload]
		if len(payload) < 3 {
			return nil, nil
		}
		fuHdr := payload[2]
		start := (fuHdr & 0x80) != 0
		end := (fuHdr & 0x40) != 0
		origType := fuHdr & 0x3F
		if start {
			hdr0 := (payload[0] & 0x81) | (origType << 1)
			hdr1 := payload[1]
			*fuBuf = append((*fuBuf)[:0], 0, 0, 0, 1, hdr0, hdr1)
			*fuBuf = append(*fuBuf, payload[3:]...)
		} else if len(*fuBuf) > 0 {
			*fuBuf = append(*fuBuf, payload[3:]...)
		} else {
			return nil, nil
		}
		if end {
			out := make([]byte, len(*fuBuf))
			copy(out, *fuBuf)
			*fuBuf = (*fuBuf)[:0]
			return out, nil
		}
		return nil, nil
	default:
		return nil, nil
	}
}

func (a *rtpFrameAssembler) depacketizeRange(startSeq, endSeq uint16) []byte {
	var frame []byte
	invalid := false
	var h264 codecs.H264Packet
	var hevcFUBuf []byte

	for s := startSeq; ; s++ {
		p := a.pkts[s]
		delete(a.pkts, s)
		delete(a.arrived, s)

		var nalu []byte
		var err error
		if a.isHEVC {
			nalu, err = depacketizeH265(p.Payload, &hevcFUBuf)
		} else {
			nalu, err = h264.Unmarshal(p.Payload)
		}
		if err != nil || len(frame)+len(nalu) > stream.MaxVideoFrameSize {
			invalid = true
		}
		if !invalid && len(nalu) > 0 {
			frame = append(frame, nalu...)
		}
		if s == endSeq {
			break
		}
	}
	if invalid {
		return nil
	}
	return frame
}

func (a *rtpFrameAssembler) shouldSkipGap(gapSeq uint16, now time.Time) bool {
	if len(a.pkts)-int(uint16(gapSeq-a.expectedSeq)) > 1024 {
		return true
	}
	var earliest time.Time
	hasAfter := false
	for seq, t := range a.arrived {
		if seqDiff(seq, gapSeq) > 0 {
			if !hasAfter || t.Before(earliest) {
				earliest = t
				hasAfter = true
			}
		}
	}
	if !hasAfter {
		return false
	}
	expired := now.Sub(earliest) >= a.maxWait
	if expired && a.stats != nil {
		a.stats.timeout()
	}
	return expired
}

func (a *rtpFrameAssembler) lowestBufferedSeq() uint16 {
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

func (a *rtpFrameAssembler) skipBrokenFrame(brokenTS uint32) {
	a.droppedTS = brokenTS
	a.hasDroppedTS = true
	if len(a.pkts) == 0 {
		return
	}
	seqs := make([]uint16, 0, len(a.pkts))
	for seq := range a.pkts {
		seqs = append(seqs, seq)
	}
	sort.Slice(seqs, func(i, j int) bool {
		return seqBefore(seqs[i], seqs[j])
	})

	for _, seq := range seqs {
		p := a.pkts[seq]
		if p.Timestamp != brokenTS {
			a.dropUntil(seq)
			return
		}
		if p.Marker {
			a.dropUntil(seq + 1)
			return
		}
	}
	last := seqs[len(seqs)-1]
	a.dropUntil(last + 1)
}

func (a *rtpFrameAssembler) dropUntil(newExpected uint16) {
	for seq := range a.pkts {
		if seqBefore(seq, newExpected) {
			delete(a.pkts, seq)
			delete(a.arrived, seq)
		}
	}
	a.scanning = false
	a.expectedSeq = newExpected
}
