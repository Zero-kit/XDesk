package stream

import (
	"bytes"
	"iter"
)

// AnnexBNALUs yields read-only views of an Annex-B access unit. Trim the
// optional leading zero in the four-byte prefix and never expose spare
// capacity from the following NAL to a caller appending to a view.
func AnnexBNALUs(data []byte) iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		start := bytes.Index(data, []byte{0, 0, 1})
		if start < 0 {
			return
		}
		for data = data[start+3:]; len(data) > 0; {
			i := bytes.Index(data, []byte{0, 0, 1})
			if i < 0 {
				yield(data[:len(data):len(data)])
				return
			}
			end := i
			if end > 0 && data[end-1] == 0 {
				end--
			}
			if end > 0 && !yield(data[:end:end]) {
				return
			}
			data = data[i+3:]
		}
	}
}

// DecoderAccessUnitReady identifies a random access frame that can be submitted
// after a transport switch without using decoder state from the old sender.
func DecoderAccessUnitReady(data []byte, hevc bool) bool {
	_, _, ready := inspectAnnexB(data, hevc)
	return ready
}

// AnnexBFrameKind distinguishes an intra picture from standalone codec
// parameters. A bare keyframe can use parameters delivered separately on
// the same route, but only DecoderAccessUnitReady allows a new route.
func AnnexBFrameKind(data []byte, hevc bool) (key, headersOnly bool) {
	key, headersOnly, _ = inspectAnnexB(data, hevc)
	return
}

// Each sample contains one access unit. Stop at its first VCL NAL even for
// deltas: scanning a whole picture for another start code is unnecessary.
func inspectAnnexB(data []byte, hevc bool) (key, headersOnly, ready bool) {
	vps, sps, pps := !hevc, false, false
	for {
		i := bytes.Index(data, []byte{0, 0, 1})
		if i < 0 || len(data)-i < 4 {
			return false, headersOnly, false
		}
		data = data[i+3:]
		// Reject a header truncated by the next three- or four-byte prefix.
		complete := len(data) >= 2 && (data[1] != 0 ||
			!bytes.HasPrefix(data[1:], []byte{0, 0, 1}) && !bytes.HasPrefix(data[1:], []byte{0, 0, 0, 1}))
		if hevc {
			// Consecutive start codes do not describe a TRAIL_N slice.
			if data[0] == 0 && (len(data) < 2 || data[1] == 0) {
				continue
			}
			t := (data[0] >> 1) & 63
			if t <= 31 {
				return t >= 16 && t <= 21, false, t >= 19 && t <= 21 && complete && vps && sps && pps
			}
			switch t {
			case 32:
				headersOnly, vps = true, complete
			case 33:
				headersOnly, sps = true, complete
			case 34:
				headersOnly, pps = true, complete
			}
		} else {
			t := data[0] & 31
			if t >= 1 && t <= 5 {
				return t == 5, false, t == 5 && complete && sps && pps
			}
			switch t {
			case 7:
				headersOnly, sps = true, complete
			case 8:
				headersOnly, pps = true, complete
			}
		}
	}
}
