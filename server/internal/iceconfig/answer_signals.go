package iceconfig

import (
	"bytes"
	"encoding/json"
	"sync"
)

// AnswerSignals sends one SDP answer followed by trickled candidates for the
// same offer. ICE callbacks only queue data. The elected sender owns all writes
// until the queue drains, and a failed write closes signaling for this offer.
type AnswerSignals struct {
	Send          func(string, json.RawMessage) bool
	mu            sync.Mutex
	pending       []json.RawMessage
	answerStarted bool
	sending       bool
	failed        bool
}

func (s *AnswerSignals) Candidate(raw json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed || len(s.pending) >= 64 {
		return
	}
	s.pending = append(s.pending, bytes.Clone(raw))
	if s.answerStarted && !s.sending {
		s.sending = true
		go s.flushCandidates()
	}
}

func (s *AnswerSignals) Answer(raw json.RawMessage) bool {
	s.mu.Lock()
	if s.answerStarted {
		s.mu.Unlock()
		return false
	}
	s.answerStarted = true
	s.sending = true
	s.mu.Unlock()

	if !s.Send("rtc.answer", raw) {
		return s.fail()
	}
	return s.flushCandidates()
}

func (s *AnswerSignals) flushCandidates() bool {
	for {
		s.mu.Lock()
		if len(s.pending) == 0 {
			s.pending = nil
			s.sending = false
			s.mu.Unlock()
			return true
		}
		candidate := s.pending[0]
		s.pending[0] = nil
		s.pending = s.pending[1:]
		s.mu.Unlock()
		if !s.Send("rtc.ice", candidate) {
			return s.fail()
		}
	}
}

func (s *AnswerSignals) fail() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed = true
	s.sending = false
	s.pending = nil
	return false
}
