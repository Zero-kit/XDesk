package qstream

import (
	"encoding/binary"
	"errors"

	"github.com/quic-go/quic-go"
)

// Opus travels independently of video GOP replacement and reliable control.
// Late datagrams must not be decoded after a more recent Opus frame.
const (
	opusFirst = 0x06
	opusLast  = 0x07
)

func (hc *HostConn) WriteAudio(opus []byte) error {
	if len(opus) == 0 || len(opus) > 1275 {
		return errors.New("invalid Opus packet size")
	}
	seq := hc.audioSeq.Add(1)
	send := func(kind byte, data []byte) error {
		pkt := make([]byte, 5+len(data))
		pkt[0] = kind
		binary.BigEndian.PutUint32(pkt[1:], seq)
		copy(pkt[5:], data)
		return hc.conn.SendDatagram(pkt)
	}
	err := send(MsgOpus, opus)
	var oversized *quic.DatagramTooLargeError
	if errors.As(err, &oversized) {
		// At most 638 bytes per half, well below QUIC's minimum path MTU.
		half := len(opus) / 2
		if err = send(opusFirst, opus[:half]); err != nil {
			return err
		}
		err = send(opusLast, opus[half:])
	}
	if err != nil {
		return err
	}
	// Lightweight 2:1 XOR parity FEC for Opus datagrams: recovers any single lost
	// audio packet in a (2k, 2k+1) pair immediately without retransmission RTT.
	if len(opus) <= 1180 {
		hc.fecMu.Lock()
		if seq&1 == 0 {
			hc.fecPrevSeq = seq
			hc.fecPrevData = append(hc.fecPrevData[:0], opus...)
			hc.fecMu.Unlock()
		} else if hc.fecPrevSeq == seq-1 && len(hc.fecPrevData) > 0 && len(hc.fecPrevData) <= 1180 {
			prev := append([]byte(nil), hc.fecPrevData...)
			baseSeq := hc.fecPrevSeq
			hc.fecPrevData = hc.fecPrevData[:0]
			hc.fecMu.Unlock()
			maxLen := max(len(prev), len(opus))
			fec := make([]byte, 9+maxLen)
			fec[0] = MsgOpusFEC
			binary.BigEndian.PutUint32(fec[1:5], baseSeq)
			binary.BigEndian.PutUint16(fec[5:7], uint16(len(prev)))
			binary.BigEndian.PutUint16(fec[7:9], uint16(len(opus)))
			copy(fec[9:], prev)
			for i := range opus {
				fec[9+i] ^= opus[i]
			}
			_ = hc.conn.SendDatagram(fec)
		} else {
			hc.fecMu.Unlock()
		}
	}
	return nil
}

type audioParts struct {
	seq         uint32
	first, last []byte
}

type audioFrameSlot struct {
	valid bool
	seq   uint32
	data  []byte
}

type audioFECSlot struct {
	valid      bool
	baseSeq    uint32
	lenA, lenB int
	xor        []byte
}

type audioAssembler struct {
	parts  [8]audioParts
	recent [8]audioFrameSlot
	fec    [4]audioFECSlot
}

func (a *audioAssembler) recordFrame(seq uint32, data []byte) {
	a.recent[seq%8] = audioFrameSlot{
		valid: true,
		seq:   seq,
		data:  append([]byte(nil), data...),
	}
}

func (a *audioAssembler) findFrame(seq uint32) ([]byte, bool) {
	slot := &a.recent[seq%8]
	if slot.valid && slot.seq == seq {
		return slot.data, true
	}
	return nil, false
}

func (a *audioAssembler) tryRecover(baseSeq uint32) (uint16, []byte) {
	f := &a.fec[(baseSeq>>1)%4]
	if !f.valid || f.baseSeq != baseSeq {
		return 0, nil
	}
	dA, hasA := a.findFrame(baseSeq)
	dB, hasB := a.findFrame(baseSeq + 1)
	if hasA == hasB {
		if hasA && hasB {
			f.valid = false
		}
		return 0, nil
	}
	var missingSeq uint32
	var missingLen int
	var known []byte
	if !hasA {
		missingSeq, missingLen, known = baseSeq, f.lenA, dB
	} else {
		missingSeq, missingLen, known = baseSeq+1, f.lenB, dA
	}
	f.valid = false
	if missingLen <= 0 || missingLen > len(f.xor) || missingLen > 1275 {
		return 0, nil
	}
	out := make([]byte, missingLen)
	copy(out, f.xor[:missingLen])
	for i := 0; i < len(known) && i < missingLen; i++ {
		out[i] ^= known[i]
	}
	a.recordFrame(missingSeq, out)
	return uint16(missingSeq), out
}

func (a *audioAssembler) accept(pkt []byte) (uint16, []byte) {
	if len(pkt) <= 5 || len(pkt) > 1280 {
		return 0, nil
	}
	if pkt[0] == MsgOpusFEC {
		if len(pkt) < 10 {
			return 0, nil
		}
		baseSeq := binary.BigEndian.Uint32(pkt[1:5])
		lenA := int(binary.BigEndian.Uint16(pkt[5:7]))
		lenB := int(binary.BigEndian.Uint16(pkt[7:9]))
		xorData := pkt[9:]
		if lenA > len(xorData) || lenB > len(xorData) || len(xorData) > 1275 {
			return 0, nil
		}
		a.fec[(baseSeq>>1)%4] = audioFECSlot{
			valid:   true,
			baseSeq: baseSeq,
			lenA:    lenA,
			lenB:    lenB,
			xor:     append([]byte(nil), xorData...),
		}
		return a.tryRecover(baseSeq)
	}
	seq := binary.BigEndian.Uint32(pkt[1:])
	if pkt[0] == MsgOpus {
		data := pkt[5:]
		a.recordFrame(seq, data)
		return uint16(seq), data
	}
	if (pkt[0] != opusFirst && pkt[0] != opusLast) || len(pkt) > 643 {
		return 0, nil
	}
	slot := &a.parts[seq%8]
	if slot.seq != seq {
		*slot = audioParts{seq: seq}
	}
	if pkt[0] == opusFirst {
		slot.first = pkt[5:]
	} else {
		slot.last = pkt[5:]
	}
	if slot.first == nil || slot.last == nil {
		return 0, nil
	}
	data := append(slot.first, slot.last...)
	*slot = audioParts{}
	if len(data) > 1275 {
		return 0, nil
	}
	a.recordFrame(seq, data)
	return uint16(seq), data
}

func (cc *ClientConn) receiveAudio(play func(uint16, []byte)) {
	var parts audioAssembler
	for {
		pkt, err := cc.conn.ReceiveDatagram(cc.ctx)
		if err != nil {
			return
		}
		if seq, data := parts.accept(pkt); data != nil {
			play(seq, data)
			// If this frame arrived after its FEC parity packet, recover the missing sibling too.
			if len(pkt) >= 5 && pkt[0] != MsgOpusFEC {
				fullSeq := binary.BigEndian.Uint32(pkt[1:5])
				if recSeq, recData := parts.tryRecover(fullSeq &^ 1); recData != nil {
					play(recSeq, recData)
				}
			}
		}
	}
}
