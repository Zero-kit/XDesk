//go:build linux && !android

package hostagent

import (
	"testing"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
)

func TestX11ClipboardEventSurvivesProtocolError(t *testing.T) {
	calls, events := 0, 0
	readX11ClipboardEvents(t.Context(), func() (xgb.Event, xgb.Error) {
		calls++
		switch calls {
		case 1:
			return nil, xproto.WindowError{}
		case 2:
			return xfixes.SelectionNotifyEvent{}, nil
		default:
			return nil, nil
		}
	}, func() { events++ })
	if calls != 3 || events != 1 {
		t.Fatalf("got %d reads and %d notifications, want 3 and 1", calls, events)
	}
}
