package hostagent

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"time"

	"xdesk/server/internal/stream"
)

// FFmpeg's raw OBU muxer can insert a temporal delimiter after stats_mux_pre
// measures the packet. IVF lengths count the bytes actually written, even on
// a pipe, and let us deliver a static desktop's final update without lookahead.
type av1IVFReader struct {
	ctx      context.Context
	meter    *captureCounters
	pressure av1Pressure
	started  bool
	header   [32]byte
}

func (d *av1IVFReader) read(r io.Reader) ([]byte, error) {
	var readStart time.Time
	if d.meter != nil {
		readStart = time.Now()
	}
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
		if rate := le.Uint32(h[16:]); d.meter != nil && rate != 0 {
			d.pressure.tick = time.Second * time.Duration(le.Uint32(h[20:])) / time.Duration(rate)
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
	// Only the live reader can advance past its first frame. The
	// candidate waits for activation in WriteSample on that frame.
	if d.meter != nil && d.ctx.Err() == nil {
		out := time.Now()
		first := d.pressure.prevOut.IsZero()
		slow := d.pressure.sample(le.Uint64(h[4:]), readStart, out)
		if slow {
			d.meter.av1SlowAt.Store(out.UnixMilli())
		} else if !first && d.meter.av1SlowAt.Load() != 0 {
			d.meter.av1SlowAt.Store(0)
		}
	}
	return data, nil
}
