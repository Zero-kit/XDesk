package iceconfig

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestAnswerSignalsQueueWhileAnswerIsWriting(t *testing.T) {
	writing := make(chan struct{})
	resume := make(chan struct{})
	finished := make(chan bool, 1)
	var got []string
	s := AnswerSignals{}
	s.Send = func(kind string, payload json.RawMessage) bool {
		got = append(got, kind+":"+string(payload))
		if kind == "rtc.answer" {
			s.Candidate(json.RawMessage("2")) // A callback may reenter the queue.
			close(writing)
			<-resume
		}
		return true
	}
	s.Candidate(json.RawMessage("1"))
	go func() { finished <- s.Answer(json.RawMessage("0")) }()
	select {
	case <-writing:
	case <-time.After(time.Second):
		close(resume)
		t.Fatal("answer did not reach the writer")
	}

	queued := make(chan struct{})
	go func() {
		s.Candidate(json.RawMessage("3"))
		close(queued)
	}()
	select {
	case <-queued:
	case <-time.After(time.Second):
		close(resume)
		t.Fatal("candidate callback waited for the network write")
	}
	close(resume)
	select {
	case ok := <-finished:
		if !ok || !slices.Equal(got, []string{"rtc.answer:0", "rtc.ice:1", "rtc.ice:2", "rtc.ice:3"}) {
			t.Fatalf("success=%t, signals=%v", ok, got)
		}
	case <-time.After(time.Second):
		t.Fatal("answer did not finish")
	}
}

func TestAnswerSignalsStopsAfterFailedCandidate(t *testing.T) {
	calls := make(chan string, 4)
	s := AnswerSignals{Send: func(kind string, payload json.RawMessage) bool {
		calls <- kind + ":" + string(payload)
		return string(payload) != "1"
	}}
	s.Candidate(json.RawMessage("1"))
	s.Candidate(json.RawMessage("2"))
	if s.Answer(json.RawMessage("0")) {
		t.Fatal("answer reported success after a candidate write failed")
	}
	s.Candidate(json.RawMessage("3"))
	if s.Answer(json.RawMessage("4")) {
		t.Fatal("retired offer accepted another answer")
	}
	if len(calls) != 2 {
		t.Fatalf("expected only two writes, got %d", len(calls))
	}
	if first, second := <-calls, <-calls; first != "rtc.answer:0" || second != "rtc.ice:1" {
		t.Fatalf("unexpected send order: %s, %s", first, second)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.failed || len(s.pending) != 0 || s.sending || len(calls) != 0 {
		t.Fatal("failed offer retained or sent additional candidates")
	}
}

func TestLateCandidateDoesNotWaitForWriter(t *testing.T) {
	writing := make(chan struct{})
	resume := make(chan struct{})
	sent := make(chan string, 2)
	s := AnswerSignals{Send: func(kind string, raw json.RawMessage) bool {
		if kind == "rtc.answer" {
			return true
		}
		if string(raw) == "1" {
			close(writing)
			<-resume
		}
		sent <- string(raw)
		return true
	}}
	if !s.Answer(json.RawMessage("0")) {
		t.Fatal("answer failed")
	}
	callback := make(chan struct{})
	go func() {
		s.Candidate(json.RawMessage("1"))
		close(callback)
	}()
	select {
	case <-callback:
	case <-time.After(time.Second):
		close(resume)
		t.Fatal("late callback blocked on the writer")
	}
	select {
	case <-writing:
	case <-time.After(time.Second):
		close(resume)
		t.Fatal("late candidate did not reach the writer")
	}
	raw := json.RawMessage("2")
	s.Candidate(raw)
	raw[0] = '3'
	close(resume)
	for _, want := range []string{"1", "2"} {
		select {
		case got := <-sent:
			if got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for %s", want)
		}
	}
}
