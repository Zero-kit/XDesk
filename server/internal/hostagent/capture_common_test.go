package hostagent

import (
	"bytes"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

type recordingSampleWriter struct {
	samples [][]byte
}

func (r *recordingSampleWriter) WriteSample(s media.Sample) error {
	r.samples = append(r.samples, append([]byte(nil), s.Data...))
	return nil
}

func TestFlushCompleteNALUsCodecHEVC(t *testing.T) {
	vps := []byte{0x00, 0x00, 0x00, 0x01, 0x40, 0x01, 0x11}
	sps := []byte{0x00, 0x00, 0x00, 0x01, 0x42, 0x01, 0x22}
	pps := []byte{0x00, 0x00, 0x00, 0x01, 0x44, 0x01, 0x33}
	idr := []byte{0x00, 0x00, 0x00, 0x01, 0x26, 0x01, 0x80, 0x44}
	trail := []byte{0x00, 0x00, 0x00, 0x01, 0x02, 0x01, 0x80, 0x55}
	tail := []byte{0x00, 0x00, 0x00, 0x01, 0x02, 0x01, 0x80}

	var buf []byte
	buf = append(buf, vps...)
	buf = append(buf, sps...)
	buf = append(buf, pps...)
	buf = append(buf, idr...)
	buf = append(buf, trail...)
	buf = append(buf, tail...)

	rec := &recordingSampleWriter{}
	rem := flushCompleteNALUsCodec(buf, rec, time.Second/60, true)

	if len(rec.samples) != 2 {
		t.Fatalf("expected 2 HEVC Access Units, got %d", len(rec.samples))
	}

	wantAU1 := append(append(append([]byte{}, vps...), sps...), pps...)
	wantAU1 = append(wantAU1, idr...)
	if !bytes.Equal(rec.samples[0], wantAU1) {
		t.Fatalf("unexpected AU1: got %x want %x", rec.samples[0], wantAU1)
	}
	if !bytes.Equal(rec.samples[1], trail) {
		t.Fatalf("unexpected AU2: got %x want %x", rec.samples[1], trail)
	}
	if !bytes.Equal(rem, tail) {
		t.Fatalf("unexpected remainder: got %x want %x", rem, tail)
	}
}
