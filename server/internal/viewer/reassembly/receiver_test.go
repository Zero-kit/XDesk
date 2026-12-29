package reassembly

import (
	"io"
	"testing"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
)

type scriptedTrack struct {
	packets []*rtp.Packet
	reads   int
}

func (*scriptedTrack) SetReadDeadline(time.Time) error { return nil }
func (*scriptedTrack) HasRTX() bool                    { return false }

func (t *scriptedTrack) ReadRTP() (*rtp.Packet, interceptor.Attributes, error) {
	if t.reads == len(t.packets) {
		return nil, nil, io.EOF
	}
	t.reads++
	return t.packets[t.reads-1], interceptor.Attributes{"read": t.reads}, nil
}

func TestReceiverSkipsPacketsAfterRouteChange(t *testing.T) {
	track := &scriptedTrack{packets: []*rtp.Packet{
		makeSingleNAL(10, 1, true, 0x61, 1),
		makeSingleNAL(10, 1, true, 0x61, 1),
		makeSingleNAL(11, 2, true, 0x61, 2),
	}}
	var traced, received int
	r := Receiver{
		Codec:     "H.264",
		GapBudget: func(time.Time) time.Duration { return 75 * time.Millisecond },
		OnPacket: func(seq uint16, now time.Time, discarded bool, attrs interceptor.Attributes, wait time.Duration) {
			traced++
			if seq != 10 || now.IsZero() || discarded != (traced == 2) || attrs.Get("read") != traced || wait != 75*time.Millisecond {
				t.Fatalf("trace %d: seq=%d, discarded=%t, attrs=%v, wait=%s", traced, seq, discarded, attrs, wait)
			}
		},
	}
	r.Read(track, func() bool { return track.reads < 3 }, func(batch Batch) {
		received++
		if batch.Bytes != 2 || batch.Dropped != 0 || batch.Refresh || len(batch.Frames) != 2-received {
			t.Fatalf("read %d: %+v", received, batch)
		}
	})
	if traced != 2 || received != 2 || track.reads != 3 {
		t.Fatalf("reads=%d traced=%d deliveries=%d", track.reads, traced, received)
	}
}
