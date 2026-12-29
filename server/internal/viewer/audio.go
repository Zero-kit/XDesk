package viewer

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4"
)

const (
	playbackChannels = 2
	opusSamples20ms  = 960 // 48 kHz, per channel
)

// One decoder per viewer. A nil PCM callback argument flushes native playback.
type audioPlayback struct {
	mu                       sync.Mutex
	next                     uint16
	started                  bool
	waiting                  map[uint16][]byte
	timer                    *time.Timer
	epoch                    uint64
	tolerance                time.Duration
	received, missing, bytes atomic.Uint64
	enabled                  bool
	play                     func([]int16)
	decoder                  *opus.Decoder
	lastSamples              int // per channel, from the latest decoded packet
	pcm                      [3 * opusSamples20ms * playbackChannels]int16
}

func (a *audioPlayback) on() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.enabled && a.play != nil
}

func (a *audioPlayback) reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.flush()
}

func (a *audioPlayback) flush() {
	a.decoder = nil
	a.lastSamples = 0
	a.started = false
	a.waiting = nil
	a.tolerance = 0
	a.cancelTimer()
	if a.play != nil {
		a.play(nil)
	}
}

func (a *audioPlayback) set(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.enabled = on
	if !on {
		a.flush()
	}
}

func (a *audioPlayback) packet(data []byte) {
	a.bytes.Add(uint64(len(data)))
	a.mu.Lock()
	defer a.mu.Unlock()
	a.decode(data)
}

func (a *audioPlayback) decode(data []byte) {
	if !a.enabled || a.play == nil || len(data) == 0 || len(data) > 1275 {
		return
	}
	if a.decoder == nil {
		d, err := opus.NewDecoderWithOutput(48000, playbackChannels)
		if err != nil {
			return
		}
		a.decoder = &d
	}
	n, err := a.decoder.DecodeToInt16(data, a.pcm[:])
	if err == nil && n > 0 && n <= len(a.pcm)/playbackChannels {
		a.lastSamples = n
		a.play(a.pcm[:playbackChannels*n])
	}
}

func (a *audioPlayback) concealLoss() {
	if a.decoder == nil || a.lastSamples == 0 {
		return
	}
	pcm := a.pcm[:playbackChannels*a.lastSamples]
	if a.decoder.DecodePLC(pcm) != nil {
		// Long CELT packets need shorter PLC calls. Modes that cannot
		// conceal a short packet still need silence of the right duration.
		for offset := 0; offset < len(pcm); offset += opusSamples20ms * playbackChannels {
			end := min(offset+opusSamples20ms*playbackChannels, len(pcm))
			part := pcm[offset:end]
			if a.decoder.DecodePLC(part) != nil {
				clear(part)
			}
		}
	}
	a.play(pcm)
}

func (s *Session) readOpus(track *webrtc.TrackRemote, active func() bool) {
	for {
		pkt, _, err := track.ReadRTP()
		if err != nil || !active() {
			return
		}
		s.mediaBytes.Add(uint64(len(pkt.Payload)))
		s.audio.sequenced(pkt.SequenceNumber, pkt.Payload)
	}
}

func (a *audioPlayback) cancelTimer() {
	a.epoch++
	if a.timer != nil {
		a.timer.Stop()
		a.timer = nil
	}
}

// In-order packets incur no delay. Hold a gap briefly for reordering, with
// more tolerance after observed reordering and a bounded PLC burst.
func (a *audioPlayback) sequenced(seq uint16, data []byte) {
	a.bytes.Add(uint64(len(data)))
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.enabled || a.play == nil || len(data) == 0 || len(data) > 1275 {
		return
	}
	if !a.started {
		a.next = seq
		a.started = true
		a.tolerance = 12 * time.Millisecond
	}
	diff := int16(seq - a.next)
	if diff < 0 || a.waiting[seq] != nil {
		return
	}
	a.received.Add(1)
	if diff > 3 {
		a.missing.Add(uint64(diff) - uint64(len(a.waiting)))
		a.cancelTimer()
		a.waiting = nil
		a.decoder = nil
		a.lastSamples = 0
		a.next = seq
	} else if diff > 0 {
		if a.waiting == nil {
			a.waiting = make(map[uint16][]byte)
		}
		a.waiting[seq] = append([]byte(nil), data...)
		if a.timer == nil {
			epoch := a.epoch
			a.timer = time.AfterFunc(a.tolerance, func() {
				a.mu.Lock()
				defer a.mu.Unlock()
				if epoch != a.epoch {
					return
				}
				a.timer = nil
				for len(a.waiting) > 0 {
					if pkt := a.waiting[a.next]; pkt != nil {
						a.decode(pkt)
						delete(a.waiting, a.next)
					} else {
						a.missing.Add(1)
						a.concealLoss()
					}
					a.next++
				}
			})
		}
		return
	}
	a.decode(data)
	a.next++
	if len(a.waiting) > 0 {
		a.tolerance = min(40*time.Millisecond, a.tolerance+4*time.Millisecond)
		for a.waiting[a.next] != nil {
			a.decode(a.waiting[a.next])
			delete(a.waiting, a.next)
			a.next++
		}
		if len(a.waiting) == 0 {
			a.cancelTimer()
		}
	} else if a.tolerance > 12*time.Millisecond {
		a.tolerance -= time.Millisecond / 10
	}
}

func (s *Session) sendAudioPrefs() {
	s.sendControlPacket(map[string]any{"type": "audio.prefs", "audio_enabled": s.audio.on()})
}

func (s *Session) SetAudio(on bool) {
	if m := s.handover; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
	}
	if active := s.routed(); active != s {
		active.SetAudio(on)
		return
	}
	s.audio.set(on)
	s.sendAudioPrefs()
}
