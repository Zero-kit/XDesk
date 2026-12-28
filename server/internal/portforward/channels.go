package portforward

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
	"xdesk/server/internal/stream"
)

const relayPrefix = "hl_pf_"

type relayChannel struct {
	conn *websocket.Conn
}

func DialRelay(ctx context.Context, server, token, id, role string) (FrameChannel, error) {
	if len(id) <= len(relayPrefix) || id[:len(relayPrefix)] != relayPrefix {
		return nil, ErrProtocol
	}
	headers := http.Header{"Authorization": {"Bearer " + token}}
	relayURL := stream.RelayURL(server, id, role)
	conn, _, err := stream.WSDialerForURL(relayURL).DialContext(ctx, relayURL, headers)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(6 + framePayload)
	_ = conn.SetReadDeadline(time.Now().Add(65 * time.Second))
	conn.SetPingHandler(func(payload string) error {
		_ = conn.SetReadDeadline(time.Now().Add(65 * time.Second))
		return conn.WriteControl(websocket.PongMessage, []byte(payload), time.Now().Add(5*time.Second))
	})
	return &relayChannel{conn}, nil
}

func (r *relayChannel) Close() error { return r.conn.Close() }
func (r *relayChannel) Send(data []byte) error {
	_ = r.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	// Mux.send holds sendMu until Close commits this entire message. Stream
	// the relay prefix and payload directly into the WebSocket write buffer.
	w, err := r.conn.NextWriter(websocket.BinaryMessage)
	if err != nil {
		return err
	}
	if _, err = w.Write([]byte{3}); err == nil {
		_, err = w.Write(data)
	}
	if closeErr := w.Close(); err == nil {
		err = closeErr
	}
	return err
}
func (r *relayChannel) Receive() ([]byte, error) {
	kind, data, err := r.conn.ReadMessage()
	if err == nil && (kind != websocket.BinaryMessage || len(data) < 2 || data[0] != 3) {
		return nil, ErrProtocol
	}
	if err != nil {
		return nil, err
	}
	_ = r.conn.SetReadDeadline(time.Now().Add(65 * time.Second))
	return data[1:], nil
}

type rtcChannel struct {
	pc        *webrtc.PeerConnection
	dc        *webrtc.DataChannel
	incoming  chan []byte
	writable  chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

func newForwardPeer(servers []webrtc.ICEServer) (*webrtc.PeerConnection, error) {
	var settings webrtc.SettingEngine
	settings.SetIPFilter(stream.AllowICEIP)
	api := webrtc.NewAPI(webrtc.WithSettingEngine(settings))
	return api.NewPeerConnection(webrtc.Configuration{
		ICEServers:    servers,
		BundlePolicy:  webrtc.BundlePolicyMaxBundle,
		RTCPMuxPolicy: webrtc.RTCPMuxPolicyRequire,
	})
}

func attachRTC(pc *webrtc.PeerConnection, dc *webrtc.DataChannel) (*rtcChannel, <-chan struct{}) {
	channel := &rtcChannel{pc: pc, dc: dc, incoming: make(chan []byte, 512), writable: make(chan struct{}, 1), done: make(chan struct{})}
	opened := make(chan struct{})
	dc.OnOpen(func() { close(opened) })
	dc.OnClose(func() { _ = channel.Close() })
	dc.OnError(func(error) { _ = channel.Close() })
	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		if msg.IsString || len(msg.Data) > 5+framePayload {
			_ = channel.Close()
			return
		}
		if len(msg.Data) >= 5 && msg.Data[0] == muxDatagram && len(channel.incoming) >= cap(channel.incoming)/2 {
			return
		}
		select {
		case channel.incoming <- msg.Data:
		default:
			_ = channel.Close()
		}
	})
	dc.SetBufferedAmountLowThreshold(128 << 10)
	dc.OnBufferedAmountLow(func() {
		select {
		case channel.writable <- struct{}{}:
		default:
		}
	})
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			_ = channel.Close()
		}
	})
	return channel, opened
}

func (r *rtcChannel) Close() error {
	r.closeOnce.Do(func() {
		close(r.done)
		go r.pc.Close()
	})
	return nil
}

const rtcHighWater = 256 << 10

func (r *rtcChannel) sendDatagram(data []byte) error {
	if r.dc.BufferedAmount() >= rtcHighWater {
		return nil
	}
	return r.dc.Send(data)
}

func (r *rtcChannel) Send(data []byte) error {
	if r.dc.BufferedAmount() < rtcHighWater {
		return r.dc.Send(data)
	}
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for r.dc.BufferedAmount() >= rtcHighWater {
		select {
		case <-r.writable:
		case <-timeout.C:
			_ = r.Close()
			return ErrOffline
		case <-r.done:
			return ErrOffline
		}
	}
	return r.dc.Send(data)
}

func (r *rtcChannel) Receive() ([]byte, error) {
	select {
	case <-r.done:
		return nil, ErrOffline
	case data := <-r.incoming:
		return data, nil
	}
}

func gather(ctx context.Context, pc *webrtc.PeerConnection, description webrtc.SessionDescription) (webrtc.SessionDescription, error) {
	done := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(description); err != nil {
		return webrtc.SessionDescription{}, err
	}
	select {
	case <-done:
	case <-ctx.Done():
		return webrtc.SessionDescription{}, ctx.Err()
	}
	if local := pc.LocalDescription(); local != nil {
		return *local, nil
	}
	return webrtc.SessionDescription{}, errors.New("missing local description")
}
