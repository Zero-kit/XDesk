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
	vps, sps, pps := !hevc, false, false
	for {
		i := bytes.Index(data, []byte{0, 0, 1})
		if i < 0 {
			return false
		}
		data = data[i+3:]
		// Only the first two bytes are required. Checking a short NAL locally
		// avoids walking the entire IDR body on the encoder and relay threads.
		if len(data) < 2 {
			return false
		}
		if data[0] == 0 || data[1] == 0 && (bytes.HasPrefix(data[1:], []byte{0, 0, 1}) || bytes.HasPrefix(data[1:], []byte{0, 0, 0, 1})) {
			continue
		}
		if hevc {
			switch (data[0] >> 1) & 63 {
			case 32:
				vps = true
			case 33:
				sps = true
			case 34:
				pps = true
			case 19, 20, 21:
				if vps && sps && pps {
					return true
				}
			}
		} else {
			switch data[0] & 31 {
			case 7:
				sps = true
			case 8:
				pps = true
			case 5:
				if sps && pps {
					return true
				}
			}
		}
	}
}
