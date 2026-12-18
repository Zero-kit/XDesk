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
	if !errors.As(err, &oversized) {
		return err
	}
	// At most 638 bytes per half, well below QUIC's minimum path MTU.
	half := len(opus) / 2
	if err = send(opusFirst, opus[:half]); err != nil {
		return err
	}
	return send(opusLast, opus[half:])
}

type audioParts struct {
	seq         uint32
	first, last []byte
}

type audioAssembler [8]audioParts

func (a *audioAssembler) accept(pkt []byte) (uint16, []byte) {
	if len(pkt) <= 5 || len(pkt) > 1280 {
		return 0, nil
	}
	seq := binary.BigEndian.Uint32(pkt[1:])
	if pkt[0] == MsgOpus {
		return uint16(seq), pkt[5:]
	}
	if (pkt[0] != opusFirst && pkt[0] != opusLast) || len(pkt) > 643 {
		return 0, nil
	}
	slot := &a[seq%8]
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
		}
	}
}
