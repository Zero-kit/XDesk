package controlwire

import (
	"reflect"
	"testing"
)

func TestControlPayloadFamilies(t *testing.T) {
	no, mode := false, "off"
	for _, tc := range []struct {
		raw  string
		want any
	}{
		{`{"type":"relay.ping","ts":12.5}`, &Ping{TS: 12.5}},
		{`{"type":"abr.telemetry","rtt_ms":85,"loss_pct":0.125,"dropped_delta":3}`, &Telemetry{RTTMs: 85, LossPct: 0.125, DroppedDelta: 3}},
		{`{"type":"stream.prefs","audio_enabled":false,"clipboard_mode":"off","abr_enabled":false,"fps_cap":60,"codec":"av1"}`, &Preferences{VideoPreferences: VideoPreferences{ABREnabled: &no, FPSCap: 60, Codec: "av1"}, AudioEnabled: &no, ClipboardMode: &mode}},
		{`{"type":"stream.visibility","hidden":false}`, &Capture{Hidden: &no}},
		{`{"type":"display.mode","width":2560,"height":1440,"refresh_rate":144,"display_id":2}`, &Display{Width: 2560, Height: 1440, RefreshRate: 144, DisplayID: 2}},
		{`{"type":"keyframe.req","relay_congested":true}`, &Refresh{RelayCongested: true}},
		{`{"type":"key","vk":13,"down":true}`, &Input{VK: 13, Down: true}},
		{`{"type":"mb","btn":1,"dn":true,"has_xy":true,"x":0.2,"y":0.7,"pointer_seq":17}`, &Input{Btn: 1, Dn: true, HasXY: true, X: 0.2, Y: 0.7, PointerSeq: 17}},
		{`{"type":"clipboard.image.chunk","index":3,"data":"image","paste_id":"a"}`, &Clipboard{Index: 3, Data: "image", PasteID: "a"}},
		{`{"type":"file.start","dir":"home","name":"sample","size":5000000000,"offset":4000000000,"chunks":3,"sha256":"abc"}`, &Files{Dir: "home", Name: "sample", Size: 5000000000, Offset: 4000000000, Chunks: 3, SHA256: "abc"}},
		{`{"type":"fs.get","path":"path","rate":500,"offset":77}`, &Files{Path: "path", Rate: 500, Offset: 77}},
		{`{"type":"mic.start","mic":13}`, &Microphone{Mic: 13}},
		{`{"type":"system.power","action":"sleep"}`, &Power{Action: "sleep"}},
		{`{"type":"privacy.toggle","enabled":false}`, &Privacy{Enabled: &no}},
		{`{"type":"pty.resize","cols":80,"rows":24}`, &Terminal{Cols: 80, Rows: 24}},
		{`{"type":"pty.input","data":"hello"}`, &Terminal{Data: "hello"}},
		{`{"type":"workspace.list"}`, nil},
		{`{"type":"input.reset"}`, nil},
		{`{"type":"unknown"}`, nil},
	} {
		msg, err := Parse([]byte(tc.raw))
		if err != nil {
			t.Fatal(err)
		}
		got, err := msg.Payload()
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %#v, want %#v, err=%v", msg.Type, got, tc.want, err)
		}
	}
}

func TestSeparateControlRoutingAndPayloadValidation(t *testing.T) {
	for _, raw := range []string{`{"type":1}`, `{"type":"fs.get","id":17}`, `{"type":"stream.standby","standby":"false"}`, `{"type":`} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Fatalf("accepted malformed header %s", raw)
		}
	}
	msg, err := Parse([]byte(`{"type":"pty.input","id":"tab-3","data":13}`))
	if err != nil || msg.Type != "pty.input" || msg.ID != "tab-3" {
		t.Fatal("lost routing header")
	}
	if _, err := msg.Payload(); err == nil {
		t.Fatal("accepted non-string terminal data")
	}
	msg, err = Parse([]byte(`{"type":"stream.standby","standby":false}`))
	if err != nil || msg.Standby == nil || *msg.Standby {
		t.Fatal("lost explicit standby=false")
	}
}
