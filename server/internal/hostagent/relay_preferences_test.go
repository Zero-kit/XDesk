package hostagent

import (
	"context"
	"encoding/json"
	"testing"

	"xdesk/server/internal/qstream"

	"github.com/gorilla/websocket"
)

func TestHDR10RelayStartup(t *testing.T) {
	a := &Agent{}
	ps := &peerSession{rootCtx: context.Background(), relayWS: &websocket.Conn{}, relayCtrlCh: make(chan []byte, 8)}
	prefs := []byte(`{"type":"stream.prefs","hdr10":true,"codec":"h265","ws_hevc":true,"fps_cap":60,"bitrate_kbps":1500,"remote_cursor":false,"audio_enabled":false,"hidden":true}`)
	a.seedRelayMedia(ps, prefs)
	if !ps.background || !ps.audioMuted.Load() || !ps.hdr10 || ps.hevcHint == nil || !*ps.hevcHint || ps.targetCodec != codecHEVC || ps.targetFPS != 60 || ps.targetBitrateKbps != 1500 {
		t.Fatal("first relay frame would use the wrong capture profile")
	}
	// The ordinary in-band settings immediately follow the offer. They
	// should only acknowledge the profile already used by the capture.
	a.handleControlPacket(ps, prefs)
	a.handleControlPacket(ps, []byte(`{"type":"stream.visibility","hidden":true}`))
	if ps.capDone != nil || len(ps.relayCtrlCh) == 0 {
		t.Fatal("duplicate preferences restarted capture or lost acknowledgement")
	}
	for _, raw := range []string{
		`{"type":"stream.prefs","hdr10":true,"codec":"av1"}`,
		`{"type":"stream.prefs","hdr10":true,"codec":"h265","remote_cursor":true}`,
		`{"type":"stream.prefs","hdr10":true,"codec":"h265","chroma_444":true,"remote_cursor":false}`,
	} {
		a.seedRelayMedia(ps, []byte(raw))
		if ps.hdr10 {
			t.Fatalf("started incompatible HDR10 profile %s", raw)
		}
	}
}

func TestRelayStartupOnlyAppliesMediaPreferences(t *testing.T) {
	a := &Agent{}
	p := &peerSession{rootCtx: context.Background(), relayWS: &websocket.Conn{}}
	a.seedRelayMedia(p, []byte(`{"type":"stream.standby","standby":true,"codec":"h265"}`))
	if p.standby.Load() || p.targetCodec != "" {
		t.Fatal("relay offer processed as a control packet")
	}
	p.headless = true
	a.seedRelayMedia(p, []byte(`{"type":"stream.prefs","codec":"h265","hdr10":true}`))
	if p.hdr10 || p.targetCodec != "" {
		t.Fatal("applied a video profile to a headless connection")
	}
}

func TestAV1HEVCFallbackByReceiver(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // no network writes for simulated routes
	a := new(Agent)
	for _, quic := range []bool{false, true} {
		for _, hint := range []string{"", `,"ws_hevc":true`, `,"ws_hevc":false`} {
			ps := &peerSession{rootCtx: ctx}
			raw := []byte(`{"type":"stream.prefs","codec":"av1","auto_av1":true` + hint + `}`)
			var pkt videoPreferences
			if err := json.Unmarshal(raw, &pkt); err != nil {
				t.Fatal(err)
			}
			if quic {
				ps.seedQUICMedia(pkt)
				ps.quicConn = &qstream.HostConn{}
			} else {
				ps.relayWS = &websocket.Conn{}
				a.seedRelayMedia(ps, raw)
			}
			want := hint == `,"ws_hevc":true` || (hint == "" && quic)
			if ps.targetCodec != codecAV1 || !ps.autoAV1 || allowHEVC(ps.hevcHint, quic, ps.hdr10) != want {
				t.Fatalf("quic=%t hint=%s: wrong first fallback", quic, hint)
			}
			if a.applyVideoPreferences(ps, pkt) || a.applyVideoPreferences(ps, videoPreferences{}) {
				t.Fatal("duplicate or missing preference restarted capture")
			}
			if allowHEVC(ps.hevcHint, quic, ps.hdr10) != want {
				t.Fatal("missing preference overwrote the last advertised capability")
			}
			other := !want
			if !a.applyVideoPreferences(ps, videoPreferences{WSHEVC: &other}) || allowHEVC(ps.hevcHint, quic, ps.hdr10) != other {
				t.Fatal("updated receiver capability ignored")
			}
			yes, no := true, false
			a.applyVideoPreferences(ps, videoPreferences{Codec: "h265", HDR10: &yes, WSHEVC: &no})
			if ps.hdr10 || allowHEVC(ps.hevcHint, quic, ps.hdr10) {
				t.Fatal("HDR overrode receiver's HEVC exclusion")
			}
		}
	}
}
