package mobilecore

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/viewer"
)

func TestVideoFrameKind(t *testing.T) {
	h264Config := []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1}
	h265Config := []byte{0, 0, 0, 1, 0x40, 1, 0, 0, 1, 0x42, 1, 0, 0, 1, 0x44, 1}
	for _, tc := range []struct {
		codec string
		data  []byte
		kind  int32
	}{
		{"H.264", h264Config, videoConfig},
		{"H.264", append(h264Config, 0, 0, 1, 0x21, 1), videoDelta},
		{"H.264", append(h264Config, 0, 0, 1, 0x65, 1), videoKey},
		{"H.265", h265Config, videoConfig},
		{"H.265", append(h265Config, 0, 0, 1, 0x02, 1), videoDelta},
		{"H.265", append(h265Config, 0, 0, 1, 0x26, 1), videoKey},
		{"AV1", []byte{0x0a, 1, 0}, videoDelta},
		{"AV1", []byte{0x0a, 1, 0, 0x32, 1, 0}, videoKey},
	} {
		if got := videoFrameKind(tc.data, tc.codec); got != tc.kind {
			t.Errorf("%s frame %x: kind %d, want %d", tc.codec, tc.data, got, tc.kind)
		}
	}
}

// Exercise the same public Config and relay.request as the Android binding.
// Device OS includes the architecture reported by the desktop host.
func TestMobileVideoNegotiation(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		cfg                       Config
		codec                     string
		autoAV1, hdr10, chroma444 bool
	}{
		{"eco", Config{AV1: true, Quality: "eco"}, "av1", true, false, false},
		{"limit", Config{AV1: true, VideoLimitKbps: 6000}, "av1", true, false, false},
		{"balanced high refresh", Config{AV1: true, AV1MaxFPS: 120, DeviceRefresh: 144, FPSCap: 120}, "av1", true, false, false},
		{"eco 144", Config{AV1: true, Quality: "eco", AV1MaxFPS: 144, FPSCap: 144}, "av1", true, false, false},
		{"source limited", Config{AV1: true, AV1MaxFPS: 60, DeviceRefresh: 60, FPSCap: 120}, "av1", true, false, false},
		{"decoder limited", Config{AV1: true, AV1MaxFPS: 60, DeviceRefresh: 120, FPSCap: 120}, "auto", false, false, false},
		{"no HEVC", Config{AV1: true, DisableHEVC: true, FPSCap: 120}, "av1", true, false, false},
		{"no HEVC and slow AV1", Config{AV1: true, DisableHEVC: true, AV1MaxFPS: 60, FPSCap: 120}, "h264", false, false, false},
		{"manual codec", Config{AV1: true, Codec: "av1", AV1MaxFPS: 60, DeviceRefresh: 120, FPSCap: 120}, "av1", false, false, false},
		{"original unrestricted", Config{AV1: true, Quality: "original", FPSCap: 120}, "auto", false, false, false},
		{"original limited", Config{AV1: true, Quality: "original", FPSCap: 120, VideoLimitKbps: 15000}, "av1", true, false, false},
		{"unsupported size", Config{AV1: true, AV1MaxFPS: -1, FPSCap: 30}, "auto", false, false, false},
		{"no decoder", Config{Quality: "eco"}, "auto", false, false, false},
		{"hdr", Config{AV1: true, Quality: "eco", HDR10: true}, "h265", false, true, false},
		{"chroma", Config{AV1: true, Quality: "eco", HDR10: true, Chroma444: true}, "h264", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := make(chan map[string]any, 1)
			up := websocket.Upgrader{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := up.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer c.Close()
				if r.URL.Path == "/ws" {
					_ = c.WriteJSON(map[string]string{"type": "ws.ready", "to": "peer"})
					var msg struct {
						Type    string
						Payload map[string]any
					}
					if c.ReadJSON(&msg) == nil && msg.Type == "relay.request" {
						request <- msg.Payload
					}
				}
				_, _, _ = c.ReadMessage()
			}))
			defer srv.Close()
			cfg := tc.cfg
			cfg.ServerURL, cfg.DeviceID, cfg.DeviceOS = srv.URL, "host", "windows amd64"
			cfg.TransportMode = "ws-relay"
			cfg.SetEndpointKey(mobilePairingKey)
			s := NewSession(&cfg, nil)
			s.Start()
			defer s.Close()
			select {
			case p := <-request:
				if p["codec"] != tc.codec || (p["auto_av1"] == true) != tc.autoAV1 ||
					p["ws_hevc"] != (!cfg.DisableHEVC && tc.codec != "h264") ||
					p["hdr10"] != tc.hdr10 || p["chroma_444"] != tc.chroma444 {
					t.Fatalf("unexpected mobile negotiation %v", p)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("missing relay request")
			}
		})
	}
}

func TestVideoRouteSeparatesSessionsHandoverAndRange(t *testing.T) {
	s := NewSession(&Config{HDR10: true}, nil)
	relay := s.videoFrame(nil, "H.265", true)
	if relay.id == 0 || s.videoFrame(nil, "H.265", true) != relay {
		t.Fatal("route changed within one stream")
	}

	// Simulate the decoder seeing another viewer, then the original viewer
	// again, as when a warm relay resumes after a failed promotion.
	original := s.session
	s.session = viewer.NewSession(viewer.Config{}, viewer.Callbacks{})
	direct := s.videoFrame(nil, "H.265", true)
	s.session = original
	resumed := s.videoFrame(nil, "H.265", true)
	if direct.id <= relay.id || resumed.id <= direct.id || direct.owner == relay.owner {
		t.Fatal("stale frame can confirm another route")
	}
	s.VideoDecoderFailed(direct.id)
	s.VideoPresented(relay.id, 12, false)
	if s.session.MetricsData(0, 0).Dropped != 0 {
		t.Fatal("stale decoder drops counted on the live route")
	}
	s.VideoPresented(resumed.id, 3, false)
	if s.session.MetricsData(0, 0).Dropped != 3 {
		t.Fatal("live decoder drops missing from metrics")
	}
	if s.video != resumed {
		t.Fatal("obsolete decoder modified the resumed route")
	}
	if !s.VideoDecoderFailed(resumed.id) || !s.videoFrame(nil, "H.265", true).failed {
		t.Fatal("still sending Main10 frames to a failed decoder")
	}
	sdr := s.videoFrame(nil, "H.265", false)
	if sdr.failed || sdr.id <= resumed.id || sdr.hdr10 {
		t.Fatal("failed Main10 suppressed same-codec SDR fallback")
	}
	replacement := NewSession(nil, nil).videoFrame(nil, "H.265", false)
	if replacement.id <= sdr.id {
		t.Fatal("a recreated session reused the previous decoder ID")
	}
}

type chromaListener struct {
	Listener
	report chan [2]bool
}

func (r *chromaListener) OnChroma444(requested, active bool) {
	r.report <- [2]bool{requested, active}
}
func (*chromaListener) OnNotice(string) {}

func TestVideoRouteRejectsOnlyActualAVC444(t *testing.T) {
	r := &chromaListener{report: make(chan [2]bool, 2)}
	s := NewSession(&Config{Chroma444: true}, r)
	avc444 := []byte{0, 0, 1, 9, 1, 0, 0, 0, 1, 0x67, 244, 0, 40, 0x90}
	avc420 := []byte{0, 0, 1, 0x67, 100, 0, 40, 0xa0}
	delta := []byte{0, 0, 1, 0x41, 1}
	before := s.videoFrame(avc420, "H.264", false)
	if before.avc444 || s.VideoDecoderFailed(before.id) {
		t.Fatal("plain AVC should retry a keyframe even if 4:4:4 was requested")
	}
	full := s.videoFrame(avc444, "H.264", false)
	if !full.avc444 || full.id <= before.id || s.videoFrame(delta, "H.264", false) != full {
		t.Fatal("4:4:4 format was not preserved across split frames")
	}
	if !s.VideoDecoderFailed(full.id) || !s.videoFrame(delta, "H.264", false).failed {
		t.Fatal("unsupported AVC 4:4:4 did not trigger fallback")
	}
	select {
	case report := <-r.report:
		if report != [2]bool{true, false} {
			t.Fatalf("incorrect HUD chroma state %v", report)
		}
	case <-time.After(time.Second):
		t.Fatal("no callback after decoder fallback")
	}
	resumed := s.videoFrame(avc420, "H.264", false)
	if resumed.failed || resumed.avc444 || resumed.id <= full.id {
		t.Fatal("AVC 4:2:0 was not resumed after decoder fallback")
	}
}
