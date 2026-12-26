package hostagent

import (
	"encoding/binary"
	"fmt"
	"io"

	"xdesk/server/internal/stream"
)

// FFmpeg's raw OBU muxer can insert a temporal delimiter after stats_mux_pre
// measures the packet. IVF lengths count the bytes actually written, even on
// a pipe, and let us deliver a static desktop's final update without lookahead.
type av1IVFReader struct {
	started bool
	header  [32]byte
}

func (d *av1IVFReader) read(r io.Reader) ([]byte, error) {
	le := binary.LittleEndian
	h := d.header[:]
	if !d.started {
		if _, err := io.ReadFull(r, h); err != nil {
			return nil, err
		}
		if string(h[:4]) != "DKIF" || le.Uint16(h[4:]) != 0 || le.Uint16(h[6:]) != 32 ||
			string(h[8:12]) != "AV01" || le.Uint16(h[12:]) == 0 || le.Uint16(h[14:]) == 0 {
			return nil, fmt.Errorf("invalid AV1 IVF header")
		}
	}
	if _, err := io.ReadFull(r, h[:12]); err != nil {
		return nil, err
	}
	size := le.Uint32(h)
	if size == 0 || size > stream.MaxVideoFrameSize {
		return nil, fmt.Errorf("invalid AV1 frame length %d", size)
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, err
	}
	if !d.started {
		if !av1DecoderReady(data) {
			return nil, fmt.Errorf("missing initial AV1 sequence and keyframe")
		}
		d.started = true
	}
	return data, nil
}
