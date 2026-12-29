package rtpsend

import (
	"slices"

	"xdesk/server/internal/stream"
)

// H265Payloader packetizes Annex-B HEVC NAL units per RFC 7798 (Single NAL Unit + FU type 49).
type H265Payloader struct{}

func (p *H265Payloader) Payload(mtu uint16, payload []byte) [][]byte {
	if len(payload) == 0 || mtu < 4 {
		return nil
	}
	maxSize := int(mtu)
	var out [][]byte
	for nalu := range stream.AnnexBNALUs(payload) {
		if len(nalu) < 2 {
			continue
		}
		if len(nalu) <= maxSize {
			pkt := make([]byte, len(nalu))
			copy(pkt, nalu)
			out = append(out, pkt)
			continue
		}
		// RFC 7798 §4.4.3 Fragmentation Unit (FU, Type = 49).
		// 2-byte PayloadHdr keeps F, LayerId, TID from original NAL header with Type=49,
		// followed by 1-byte FU header: [S(1) | E(1) | FuType(6)].
		nalType := (nalu[0] >> 1) & 0x3F
		hdr0 := (nalu[0] & 0x81) | (49 << 1)
		hdr1 := nalu[1]
		body := nalu[2:]
		maxFrag := maxSize - 3
		count := (len(body) + maxFrag - 1) / maxFrag
		out = slices.Grow(out, count)
		// Own the payload independently of capture memory. Limit backing
		// storage per batch so a retained RTP packet cannot pin a huge IDR.
		var batch []byte
		for off := 0; off < len(body); off += maxFrag {
			end := off + maxFrag
			if end > len(body) {
				end = len(body)
			}
			var fuHdr byte = nalType
			if off == 0 {
				fuHdr |= 0x80 // S bit
			}
			if end == len(body) {
				fuHdr |= 0x40 // E bit
			}
			size := 3 + end - off
			if len(batch) < size {
				remaining := len(body) - off
				batch = make([]byte, min(64<<10, remaining+3*((remaining+maxFrag-1)/maxFrag)))
			}
			frag := batch[:size:size]
			batch = batch[size:]
			frag[0] = hdr0
			frag[1] = hdr1
			frag[2] = fuHdr
			copy(frag[3:], body[off:end])
			out = append(out, frag)
		}
	}
	return out
}
