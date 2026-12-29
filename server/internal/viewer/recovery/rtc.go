// Package recovery provides viewer-side NACK handling, gap timing, and RTP repair statistics.
package recovery

import (
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/nack"
	"github.com/pion/webrtc/v4"
)

const nackInterval = 15 * time.Millisecond

// Mirror Pion v4's RegisterDefaultInterceptors, replacing only ConfigureNack.
// Adding a second generator to the default chain would duplicate requests.
func Register(m *webrtc.MediaEngine, i *interceptor.Registry) error {
	gen, err := nack.NewGeneratorInterceptor(nack.GeneratorInterval(nackInterval), nack.GeneratorMaxNacksPerPacket(3))
	if err != nil {
		return err
	}
	resp, err := nack.NewResponderInterceptor()
	if err != nil {
		return err
	}
	m.RegisterFeedback(webrtc.RTCPFeedback{Type: "nack"}, webrtc.RTPCodecTypeVideo)
	m.RegisterFeedback(webrtc.RTCPFeedback{Type: "nack", Parameter: "pli"}, webrtc.RTPCodecTypeVideo)
	i.Add(resp)
	i.Add(gen)
	if err := webrtc.ConfigureRTCPReports(i); err != nil {
		return err
	}
	if err := webrtc.ConfigureSimulcastExtensionHeaders(m); err != nil {
		return err
	}
	return webrtc.ConfigureTWCCSender(m, i)
}

// RTT variation is a proxy for path jitter. Only gaps consume this budget.
type GapBudget struct {
	at             time.Time
	rtt, variation time.Duration
}

func (b *GapBudget) Observe(now time.Time, rtt time.Duration) {
	if b.at.IsZero() || now.Sub(b.at) > 3*time.Second {
		b.variation = 0
	} else {
		b.variation = (3*b.variation + (rtt - b.rtt).Abs()) / 4
	}
	b.at, b.rtt = now, rtt
}
func (b GapBudget) Wait(now time.Time) time.Duration {
	if b.at.IsZero() || now.Sub(b.at) > 3*time.Second {
		return 75 * time.Millisecond
	}
	return min(180*time.Millisecond, max(30*time.Millisecond, b.rtt+b.rtt/2+nackInterval+b.variation))
}
