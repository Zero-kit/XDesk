package viewer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/endpointkey"
)

func TestNativeProbeRecoversMissingDisplayOnly(t *testing.T) {
	root := NewSession(Config{ParallelDirect: true}, Callbacks{})
	root.ctx, root.cancel = context.WithCancel(context.Background())
	defer root.cancel()
	relay := stallRelay(t, root)
	close(relay.resume)
	now := time.Now()
	root.gotFirstFrame.Store(true)
	root.activeCodec, root.wsRelaySince = "H.264", now.Add(-2*time.Second)
	root.probeNativeDirect(now)
	root.probeNativeDirect(now.Add(time.Second))
	if root.handover.trial != nil || root.nativeHandoverBlock() != "awaiting-display" {
		t.Fatal("a missing snapshot should not be treated as a primary display")
	}
	root.handleControlText([]byte(`{"type":"displays.list","active_id":2,"displays":[{"id":1,"is_main":true},{"id":2}]}`))
	root.probeNativeDirect(now.Add(time.Minute))
	if root.handover.trial != nil || root.nativeHandoverBlock() != "secondary-or-managed-display" {
		t.Fatal("known secondary display must keep its relay")
	}
	root.drainRelay()
	awaitRelaySignal(t, root.relayWS.Done())
	if len(relay.packets) != 1 || string(relay.packets[0][1:]) != `{"type":"display.list"}` {
		t.Fatalf("unexpected display refreshes: %q", relay.packets)
	}
	root.handleControlText([]byte(`{"type":"displays.list","active_id":1,"displays":[{"id":1,"is_main":true}]}`))
	if !root.nativeHandoverIdle() {
		t.Fatal("primary display confirmation did not unblock direct probes")
	}
}

// Use a real WebRTC peer. There is no QUIC endpoint or STUN/TURN server, and
// only one random access frame, as on a static desktop after capture startup.
func TestNativeProbeFallsBackFromQUICToDirectRTC(t *testing.T) {
	for _, busy := range []bool{false, true} {
		name := "promote"
		if busy {
			name = "input_during_handshake"
		}
		t.Run(name, func(t *testing.T) {
			key := endpointkey.Generate()
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			host, err := webrtc.NewPeerConnection(webrtc.Configuration{})
			if err != nil {
				t.Fatal(err)
			}
			defer host.Close()
			track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "video", "xdesk")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = host.AddTrack(track); err != nil {
				t.Fatal(err)
			}
			connected := make(chan struct{}, 1)
			host.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
				if state == webrtc.PeerConnectionStateConnected {
					connected <- struct{}{}
				}
			})
			promoted := make(chan struct{}, 1)
			host.OnDataChannel(func(dc *webrtc.DataChannel) {
				dc.OnMessage(func(msg webrtc.DataChannelMessage) {
					if string(msg.Data) == `{"type":"stream.promote"}` {
						promoted <- struct{}{}
					}
				})
			})
			upgrader := websocket.Upgrader{}
			mux := http.NewServeMux()
			mux.HandleFunc("/api/ice", func(w http.ResponseWriter, _ *http.Request) {
				// Missing TURN credentials must not suppress a LAN upgrade.
				_, _ = w.Write([]byte(`{"ice_servers":[{"urls":["turn:127.0.0.1:3478"]}]}`))
			})
			mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
				ws, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer ws.Close()
				if ws.WriteJSON(signalingMsg{Type: "ws.ready", To: "viewer"}) != nil {
					return
				}
				var msg signalingMsg
				for ws.ReadJSON(&msg) == nil {
					switch msg.Type {
					case "quic.offer":
						if _, err := endpointkey.Open(key, msg.SessionID, msg.Type, msg.Payload); err != nil {
							t.Error("invalid QUIC candidate offer")
							return
						}
						// Authenticated but unusable QUIC answer forces WebRTC fallback.
						reply, err := endpointkey.Seal(key, msg.SessionID, "quic.answer", json.RawMessage(`{}`))
						if err != nil || ws.WriteJSON(signalingMsg{Type: "quic.answer", SessionID: msg.SessionID, Payload: reply}) != nil {
							return
						}
					case "rtc.offer":
						var offer webrtc.SessionDescription
						plain, err := endpointkey.Open(key, msg.SessionID, msg.Type, msg.Payload)
						if err != nil || !msg.Candidate || msg.CandidateFor == "" || json.Unmarshal(plain, &offer) != nil || host.SetRemoteDescription(offer) != nil {
							t.Error("invalid RTC candidate offer")
							return
						}
						gathered := webrtc.GatheringCompletePromise(host)
						answer, err := host.CreateAnswer(nil)
						if err != nil || host.SetLocalDescription(answer) != nil {
							t.Error("host could not answer RTC offer")
							return
						}
						select {
						case <-gathered:
						case <-ctx.Done():
							return
						}
						raw, _ := json.Marshal(host.LocalDescription())
						sealed, err := endpointkey.Seal(key, msg.SessionID, "rtc.answer", raw)
						if err != nil || ws.WriteJSON(signalingMsg{Type: "rtc.answer", SessionID: msg.SessionID, Payload: sealed}) != nil {
							return
						}
					case "rtc.ice":
						var ice webrtc.ICECandidateInit
						if json.Unmarshal(msg.Payload, &ice) == nil {
							_ = host.AddICECandidate(ice)
						}
					}
				}
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			presented := make(chan struct{}, 1)
			root := NewSession(Config{ParallelDirect: true, EndpointKey: key, ServerURL: srv.URL, DeviceID: "mac"}, Callbacks{
				OnVideoFrame:     func([]byte, string) {},
				OnVideoPresented: func() { presented <- struct{}{} },
			})
			root.ctx, root.cancel = context.WithCancel(ctx)
			defer root.Close()
			relay := stallRelay(t, root)
			close(relay.resume)
			root.gotFirstFrame.Store(true)
			root.mainDisplay.Store(true)
			root.activeCodec, root.wsRelaySince = "H.264", time.Now().Add(-2*time.Second)
			root.probeNativeDirect(time.Now())
			m := root.handover
			m.mu.Lock()
			done := m.done
			m.mu.Unlock()
			select {
			case <-connected:
			case <-ctx.Done():
				t.Fatal("RTC candidate did not connect")
			}
			if busy {
				root.SendKey(0x41, true)
			}
			idr := []byte{0, 0, 1, 0x67, 1, 0, 0, 1, 0x68, 1, 0, 0, 1, 0x65, 0x22}
			if err := track.WriteSample(media.Sample{Data: idr, Duration: 16 * time.Millisecond}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-promoted:
				awaitRelaySignal(t, presented)
				if busy || root.routed() == root || !root.routed().directReady() {
					t.Fatal("unexpected RTC promotion")
				}
			case <-done:
				m.mu.Lock()
				defer m.mu.Unlock()
				if !busy || m.failures != 0 || m.deferred != "input-held" {
					t.Fatalf("premature stop or false network failure: %q %d", m.deferred, m.failures)
				}
			case <-ctx.Done():
				t.Fatal("first RTC keyframe did not resolve candidate")
			}
		})
	}
}
