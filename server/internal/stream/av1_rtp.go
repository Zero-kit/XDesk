package stream

import "encoding/binary"

// AV1Payloader packetizes one complete low-overhead temporal unit. The
// bundled Pion payloader expects individual OBUs and caches a leading
// sequence header, which would swallow the whole first keyframe here.
type AV1Payloader struct{}

func (AV1Payloader) Payload(mtu uint16, data []byte) [][]byte {
	if mtu < 4 || len(data) == 0 || len(data) > MaxVideoFrameSize {
		return nil
	}
	capacity := int(mtu) - 1
	// A frame OBU and, on keyframes, usually one sequence header.
	packets := make([][]byte, 0, 2+len(data)/capacity)
	for len(data) > 0 {
		header, payload, rest, ok := NextAV1OBU(data)
		if !ok {
			return nil
		}
		data = rest
		kind := header[0] >> 3
		if kind == 2 || kind == 8 { // temporal delimiter and tile list
			continue
		}
		// W=1: one OBU element per packet, no RTP length field.
		flags := byte(0x10)
		if kind == obuTypeSequenceHeader && len(packets) == 0 {
			flags |= 0x08 // N: start of a new coded video sequence
		}
		// Allocate once per OBU. A full slice expression prevents appends
		// by the transport from overwriting the next packet.
		size := len(header) + len(payload)
		fragments := (size + capacity - 1) / capacity
		storage := make([]byte, size+fragments)
		for {
			n := min(len(payload), capacity-len(header))
			end := 1 + len(header) + n
			out := storage[:end:end]
			storage = storage[end:]
			out[0] = flags
			if len(header) > 0 {
				copy(out[1:], header)
				out[1] &^= 2 // OBU length not transmitted over RTP
			}
			copy(out[1+len(header):], payload[:n])
			payload = payload[n:]
			packets = append(packets, out)
			if len(payload) == 0 {
				break
			}
			out[0] |= 0x40            // Y: continuation follows
			flags, header = 0x90, nil // Z: continuation
		}
	}
	return packets
}

// AV1RTPAssembler reconstructs a single ordered temporal unit. It accepts
// aggregated packets (W=0..3) and split OBUs, and restores low-overhead
// size fields. Any invalid packet invalidates the entire temporal unit.
type AV1RTPAssembler struct {
	start int
	open  bool
}

func (a *AV1RTPAssembler) Append(frame, payload []byte, marker bool) ([]byte, bool) {
	if len(payload) < 2 {
		return nil, false
	}
	flags := payload[0]
	payload = payload[1:]
	z, y, w := flags&0x80 != 0, flags&0x40 != 0, int(flags>>4)&3
	if z != a.open || z && flags&8 != 0 || marker && y {
		return nil, false
	}
	for i := 1; ; i++ {
		size := len(payload)
		if i != w {
			length, n, ok := readLEB128(payload)
			if !ok || length > uint64(len(payload)-n) {
				return nil, false
			}
			size, payload = int(length), payload[n:]
		}
		if size == 0 || size > MaxVideoFrameSize-len(frame) {
			return nil, false
		}
		if !a.open {
			a.start = len(frame)
		}
		frame = append(frame, payload[:size]...)
		payload = payload[size:]
		last := len(payload) == 0
		a.open = last && y
		if !a.open {
			var valid bool
			frame, valid = withOBUSize(frame, a.start)
			if !valid {
				return nil, false
			}
		}
		if last {
			return frame, w == 0 || w == i
		}
	}
}

func withOBUSize(frame []byte, start int) ([]byte, bool) {
	header, body, rest, ok := NextAV1OBU(frame[start:])
	if !ok || len(rest) != 0 {
		return nil, false
	}
	if header[0]&2 != 0 {
		return frame, true
	}
	var size [binary.MaxVarintLen32]byte
	n := binary.PutUvarint(size[:], uint64(len(body)))
	if n > MaxVideoFrameSize-len(frame) {
		return nil, false
	}
	frame[start] |= 2
	index := start + len(header)
	frame = append(frame, size[:n]...)
	copy(frame[index+n:], body)
	copy(frame[index:], size[:n])
	return frame, true
}
