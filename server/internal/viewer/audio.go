package viewer

import "github.com/pion/webrtc/v4"

func (s *Session) readOpus(track *webrtc.TrackRemote, active func() bool) {
	for {
		pkt, _, err := track.ReadRTP()
		if err != nil || !active() {
			return
		}
		s.mediaBytes.Add(uint64(len(pkt.Payload)))
		s.audio.Sequenced(pkt.SequenceNumber, pkt.Payload)
	}
}

func (s *Session) sendAudioPrefs() {
	s.sendControlPacket(map[string]any{"type": "audio.prefs", "audio_enabled": s.audio.On()})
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
	s.audio.Set(on)
	s.sendAudioPrefs()
}
