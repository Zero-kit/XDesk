package viewer

import "testing"

func TestNoticeDoesNotInterruptInputOrEscapeStandby(t *testing.T) {
	var notices, statuses []string
	s := NewSession(Config{ParallelDirect: true, Chroma444: true}, Callbacks{
		OnNotice: func(msg string) { notices = append(notices, msg) },
		OnStatus: func(msg string) { statuses = append(statuses, msg) },
	})
	s.handleControlText([]byte(`{"type":"stream.state","pipeline":"encoder","requested_chroma_444":true,"chroma_444":false}`))
	s.remoteCursor.Store(true)
	s.handleControlText([]byte(`{"type":"stream.state","pipeline":"encoder","remote_cursor_unavailable":true}`))
	s.handover.active.Store(NewSession(Config{}, Callbacks{}))
	s.notifyTransientStatus("standby", 0)
	if len(notices) != 2 || notices[0] == "" || notices[1] == "" || len(statuses) != 0 {
		t.Fatalf("notices=%q statuses=%q", notices, statuses)
	}
}

func TestNoticeDefaultsToStatusWithoutSeparateUI(t *testing.T) {
	var got string
	s := NewSession(Config{}, Callbacks{OnStatus: func(msg string) { got = msg }})
	s.notifyTransientStatus("notice", 0)
	if got != "notice" {
		t.Fatalf("notice missing from status UI: %q", got)
	}
}
