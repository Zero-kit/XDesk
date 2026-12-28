package hostagent

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
	"time"
)

func TestAV1PressureRequiresSustainedMediaDrift(t *testing.T) {
	for _, tc := range []struct {
		label         string
		tick          time.Duration
		stride        uint64
		read, blocked time.Duration
		want          bool
	}{
		{"120 Hz overloaded", time.Second / 120, 1, 12 * time.Millisecond, 0, true},
		{"144 Hz overloaded", time.Second / 144, 1, 10 * time.Millisecond, 0, true},
		{"90 kHz clock", time.Second / 90000, 750, 12 * time.Millisecond, 0, true},
		{"120 Hz healthy", time.Second / 120, 1, time.Second / 120, 0, false},
		{"VFR 30 Hz", time.Second / 120, 4, time.Second / 30, 0, false},
		{"static desktop", time.Second / 120, 120, time.Second, 0, false},
		{"blocked writer", time.Second / 120, 1, 13 * time.Millisecond, 8 * time.Millisecond, false},
		{"slow transport only", time.Second / 120, 1, time.Second / 120, 3 * time.Millisecond, false},
		{"missing timebase", 0, 1, 12 * time.Millisecond, 0, false},
		{"missing PTS", time.Second / 120, 0, 12 * time.Millisecond, 0, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			p := av1Pressure{tick: tc.tick}
			start := time.Unix(1, 0)
			now := start
			var pts uint64
			p.sample(pts, now, now)
			reported := false
			for i := 0; i < 300; i++ {
				begin := now.Add(tc.blocked)
				now = begin.Add(tc.read)
				if i == 28 {
					now = now.Add(85 * time.Millisecond)
				} // one scheduling spike
				pts += tc.stride
				if p.sample(pts, begin, now) {
					if now.Sub(start) < 1500*time.Millisecond {
						t.Fatal("reported before three sustained windows")
					}
					reported = true
				}
			}
			if reported != tc.want {
				t.Fatalf("reported=%t, clock=%+v", reported, p)
			}
			if p.sample(0, now, now.Add(time.Millisecond)) || p.windows != 0 {
				t.Fatal("timestamp reset retained pressure")
			}
		})
	}
}

func TestAV1PressureActiveAutoOnly(t *testing.T) {
	c := new(captureCounters)
	ctx := context.WithValue(t.Context(), captureCounterKey{}, c)
	ctrl := captureControl{av1: true}
	if d := newAV1IVFReader(context.WithValue(ctx, captureControlKey{}, ctrl)); d.meter != nil {
		t.Fatal("monitoring manual AV1")
	}
	ctrl.autoAV1 = true
	d := newAV1IVFReader(context.WithValue(ctx, captureControlKey{}, ctrl))
	var packet [44]byte
	copy(packet[:], "DKIF")
	copy(packet[8:], "AV01")
	packet[6], packet[12], packet[14] = 32, 64, 64
	binary.LittleEndian.PutUint32(packet[16:], 120000)
	binary.LittleEndian.PutUint32(packet[20:], 1001)
	binary.LittleEndian.PutUint32(packet[32:], uint32(len(av1Sample)))
	binary.LittleEndian.PutUint64(packet[36:], 9)
	now := time.Now()
	c.av1SlowAt.Store(now.UnixMilli())
	if _, err := d.read(bytes.NewReader(append(packet[:], av1Sample...))); err != nil || d.pressure.tick != 1001*time.Second/120000 || d.pressure.prevPTS != 9 || d.meter != c || c.av1SlowAt.Load() == 0 {
		t.Fatalf("bad candidate clock=%+v, err=%v", d.pressure, err)
	}
	ps := &peerSession{autoAV1: true, targetCodec: codecAV1, applied: captureState{encodedCodec: codecAV1}}
	if !c.av1Overloaded(ps, now) || c.av1Overloaded(ps, now.Add(time.Second)) {
		t.Fatal("pressure did not expire")
	}
	ps.probing.Store(true)
	if c.av1Overloaded(ps, now) {
		t.Fatal("pressure from route probe")
	}
	ps.probing.Store(false)
	ps.standby.Store(true)
	if c.av1Overloaded(ps, now) {
		t.Fatal("pressure from standby route")
	}
	ps.standby.Store(false)
	ps.applied.encodedCodec = codecHEVC
	if c.av1Overloaded(ps, now) {
		t.Fatal("pressure from fallback encoder")
	}
	ps.applied.encodedCodec = codecAV1
	ps.autoAV1 = false
	if c.av1Overloaded(ps, now) {
		t.Fatal("pressure from manual AV1")
	}
}
