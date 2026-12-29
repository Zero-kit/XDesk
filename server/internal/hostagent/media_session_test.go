//go:build windows || (linux && cgo && !android)

package hostagent

import (
	"context"
	"testing"
	"time"

	"github.com/pion/webrtc/v4/pkg/media"
)

type invalidMedia struct{ submitted int }

func (*invalidMedia) retune(int) bool  { return false }
func (*invalidMedia) pipeline() string { return "test" }
func (s *invalidMedia) encode(_ int64, _ bool) ([]byte, error) {
	s.submitted++
	return []byte{0, 0, 0, 1, 0x61, 1}, nil
}
func (s *invalidMedia) WriteSample(media.Sample) error { panic("invalid media published") }

func TestMediaRejectsDependentStartAndFailedRetune(t *testing.T) {
	for _, retune := range []bool{true, false} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		rates := make(chan int, 1)
		if retune {
			rates <- 1800
		}
		ctx = context.WithValue(ctx, captureControlKey{}, captureControl{bitrate: rates})
		src := new(invalidMedia)
		rate := 2400
		err := runMediaSession(ctx, src, src, codecH264, 60, 0, &rate)
		cancel()
		if err == nil || rate != 2400 || retune != (src.submitted == 0) {
			t.Fatalf("retune=%v submitted=%d rate=%d err=%v", retune, src.submitted, rate, err)
		}
	}
}
