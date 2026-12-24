package portforward

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
	"github.com/quic-go/quic-go"
	"xdesk/server/internal/iceconfig"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
)

type Signal struct {
	Type            string          `json:"type"`
	Purpose         string          `json:"purpose,omitempty"`
	From            string          `json:"from,omitempty"`
	To              string          `json:"to,omitempty"`
	SessionID       string          `json:"session_id,omitempty"`
	ProtocolVersion int             `json:"protocol_version,omitempty"`
	Payload         json.RawMessage `json:"payload,omitempty"`
	Error           string          `json:"error,omitempty"`
}

type offer struct {
	Rule        *Rule                      `json:"rule,omitempty"`
	Mode        string                     `json:"mode,omitempty"`
	Description *webrtc.SessionDescription `json:"description,omitempty"`
	Token       string                     `json:"auth_token,omitempty"`
	Endpoints   []string                   `json:"endpoints,omitempty"`
	Fingerprint string                     `json:"cert_sha256,omitempty"`
}

type HostSignaling struct {
	host          *Host
	server, token string
	mu            sync.Mutex
	active        map[hostSession]context.CancelFunc
	send          func(Signal)
	ice           func() []webrtc.ICEServer
}

type hostSession struct{ from, id string }

func NewHostSignaling(host *Host, server, token string, send func(Signal), ice func() []webrtc.ICEServer) *HostSignaling {
	return &HostSignaling{host: host, server: server, token: token, send: send, ice: ice, active: make(map[hostSession]context.CancelFunc)}
}

// Handle is scoped to the host's current authenticated signaling connection.
func (s *HostSignaling) Handle(ctx context.Context, msg Signal) {
	if msg.Purpose != Purpose || msg.From == "" || msg.SessionID == "" || msg.ProtocolVersion != ProtocolVersion {
		return
	}
	key := hostSession{msg.From, msg.SessionID}
	s.mu.Lock()
	if cancel := s.active[key]; cancel != nil {
		s.mu.Unlock()
		if msg.Type == "port_forward.close" {
			cancel()
		}
		return
	}
	if msg.Type != "quic.offer" && msg.Type != "rtc.offer" && msg.Type != "relay.request" {
		s.mu.Unlock()
		return
	}
	if len(s.active) >= MaxHostSessions {
		s.mu.Unlock()
		s.reply(msg, "port_forward.error", nil, ErrLimit)
		return
	}
	if !s.host.enabled() {
		s.mu.Unlock()
		s.reply(msg, "port_forward.error", nil, ErrDisabled)
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	s.active[key] = cancel
	s.mu.Unlock()
	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.active, key)
			s.mu.Unlock()
		}()
		ctx = context.WithValue(ctx, policyEventsKey{}, func(event policyEvent) {
			if event.revoked {
				s.reply(msg, "port_forward.revoked", nil, nil)
				return
			}
			rule := Rule{ID: event.rule, Device: msg.To, TargetHost: event.host, TargetPort: event.port}
			payload := map[string]any{"action": "port_forward.denied", "rule": rule, "reason": event.reason}
			if event.ip.IsValid() {
				payload["resolved_ip"] = event.ip.String()
			}
			s.reply(msg, "port_forward.audit", payload, nil)
		})
		s.serve(ctx, msg)
	}()
}

func (h *Host) enabled() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.policy.enabled
}

func (s *HostSignaling) reply(msg Signal, kind string, payload any, err error) {
	out := Signal{Type: kind, Purpose: Purpose, To: msg.From, SessionID: msg.SessionID, ProtocolVersion: ProtocolVersion}
	if payload != nil {
		out.Payload, _ = json.Marshal(payload)
	}
	if err != nil {
		out.Error = errorCode(err)
		if errors.Is(err, ErrProtocol) {
			out.Error = ErrProtocol.Error()
		}
	}
	s.send(out)
}

func (s *HostSignaling) serve(ctx context.Context, msg Signal) (err error) {
	answered := false
	defer func() {
		if err == nil || ctx.Err() != nil {
			return
		}
		if !answered || errors.Is(err, ErrDisabled) || errors.Is(err, ErrLimit) {
			if errors.Is(err, context.DeadlineExceeded) {
				err = ErrTimeout
			}
			s.reply(msg, "port_forward.error", nil, err)
		}
	}()
	handshake, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var req offer
	if err := json.Unmarshal(msg.Payload, &req); err != nil || req.Rule == nil || req.Rule.ID == "" {
		return ErrProtocol
	}
	ctx = context.WithValue(ctx, sessionRuleKey{}, req.Rule.ID)
	switch msg.Type {
	case "quic.offer":
		if len(req.Token) != 64 {
			return ErrProtocol
		}
		cert, fingerprint, err := qstream.GeneratePinnedCert()
		if err != nil {
			return err
		}
		udp, err := net.ListenUDP("udp", &net.UDPAddr{Port: 0})
		if err != nil {
			return err
		}
		defer udp.Close()
		endpoints := qstream.DiscoverEndpoints(udp, iceconfig.STUNAddresses(s.ice()))
		transport := &quic.Transport{Conn: udp}
		defer transport.Close()
		listener, err := transport.Listen(qstream.ServerTLSConfig(cert), hostQUICConfig())
		if err != nil {
			return err
		}
		defer listener.Close()
		answered = true
		s.reply(msg, "quic.answer", offer{Endpoints: endpoints, Fingerprint: fingerprint}, nil)
		return ServeQUIC(ctx, handshake, listener, req.Token, s.host)
	case "rtc.offer":
		pc, err := newForwardPeer(s.ice())
		if err != nil {
			return err
		}
		defer pc.Close()
		channels := make(chan *rtcChannel, 1)
		var attached atomic.Bool
		pc.OnDataChannel(func(dc *webrtc.DataChannel) {
			if dc.Label() != "pf-reliable" || !dc.Ordered() || dc.MaxRetransmits() != nil || dc.MaxPacketLifeTime() != nil {
				_ = dc.Close()
				return
			}
			if !attached.CompareAndSwap(false, true) {
				_ = dc.Close()
				return
			}
			channel, opened := attachRTC(pc, dc)
			go func() {
				select {
				case <-opened:
					select {
					case channels <- channel:
					default:
						_ = channel.Close()
					}
				case <-handshake.Done():
					_ = channel.Close()
				case <-channel.done:
				}
			}()
		})
		if req.Description == nil {
			return ErrProtocol
		}
		if err := pc.SetRemoteDescription(*req.Description); err != nil {
			return err
		}
		answer, err := pc.CreateAnswer(nil)
		if err != nil {
			return err
		}
		answer, err = gather(handshake, pc, answer)
		if err != nil {
			return err
		}
		answered = true
		s.reply(msg, "rtc.answer", offer{Description: &answer}, nil)
		select {
		case channel := <-channels:
			return ServeMux(ctx, channel, s.host)
		case <-handshake.Done():
			return handshake.Err()
		}
	default:
		if req.Mode != Purpose {
			return ErrProtocol
		}
		answered = true
		s.reply(msg, "port_forward.accepted", nil, nil)
		wire, err := DialRelay(handshake, s.server, s.token, msg.SessionID, "host")
		if err != nil {
			return err
		}
		return ServeMux(ctx, wire, s.host)
	}
}

type controllerSignal struct {
	conn       *websocket.Conn
	id, target string
	revoked    atomic.Bool
	expired    atomic.Bool
	writeMu    sync.Mutex
	incoming   chan Signal
	auditAck   chan struct{}
	done       chan struct{}
}

func (s *controllerSignal) send(kind string, payload any) error {
	return s.sendBefore(kind, payload, time.Now().Add(2*time.Second))
}

func (s *controllerSignal) sendBefore(kind string, payload any, deadline time.Time) error {
	msg := Signal{Type: kind, To: s.target, Purpose: Purpose, ProtocolVersion: ProtocolVersion, SessionID: s.id}
	if payload != nil {
		msg.Payload, _ = json.Marshal(payload)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(deadline)
	return s.conn.WriteJSON(msg)
}

func (s *controllerSignal) read() {
	defer close(s.done)
	for {
		var msg Signal
		if err := s.conn.ReadJSON(&msg); err != nil {
			return
		}
		_ = s.conn.SetReadDeadline(time.Now().Add(65 * time.Second))
		if msg.Type == "port_forward.revoked" && msg.SessionID == s.id {
			s.expired.Store(msg.Error == ErrSessionExpired.Error())
			s.revoked.Store(true)
		}
		if (msg.Type == "port_forward.close" || msg.Type == "port_forward.revoked") && msg.SessionID == s.id {
			_ = s.conn.Close()
			return
		}
		if msg.Type == "port_forward.audit_ack" && msg.SessionID == s.id &&
			msg.Purpose == Purpose && msg.ProtocolVersion == ProtocolVersion {
			select {
			case s.auditAck <- struct{}{}:
			default:
			}
			continue
		}
		if msg.SessionID != s.id && msg.Type != "ws.ready" {
			continue
		}
		select {
		case s.incoming <- msg:
		default:
			_ = s.conn.Close()
			return
		}
	}
}

func (s *controllerSignal) next(ctx context.Context, kind string) (Signal, error) {
	for {
		select {
		case <-ctx.Done():
			return Signal{}, ctx.Err()
		case <-s.done:
			return Signal{}, ErrOffline
		case msg := <-s.incoming:
			switch msg.Type {
			case kind:
				return msg, nil
			case "rtc.error", "port_forward.error":
				for _, known := range operationErrors {
					if known.Error() == msg.Error {
						return msg, known
					}
				}
				if msg.Error == ErrProtocol.Error() {
					return msg, ErrProtocol
				}
				if msg.Error == "host_remote_control_disabled" {
					return msg, ErrDisabled
				}
				return msg, ErrOffline
			}
		}
	}
}

func NewDialer(server, token string) DialTransport {
	return func(ctx context.Context, rule Rule) (Transport, error) {
		var lastErr error
		for _, kind := range []string{"quic.offer", "rtc.offer", "relay.request"} {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			attempt, cancel := context.WithTimeout(ctx, 9*time.Second)
			transport, err := connect(attempt, server, token, rule, kind)
			cancel()
			if err == nil {
				return transport, nil
			}
			lastErr = errors.Join(lastErr, fmt.Errorf("%s: %w", kind, err))
			if errors.Is(err, ErrDisabled) || errors.Is(err, ErrLimit) || errors.Is(err, ErrSessionExpired) || errors.Is(err, ErrOffline) {
				break
			}
		}
		return nil, lastErr
	}
}

func connect(ctx context.Context, server, token string, rule Rule, kind string) (Transport, error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	s := &controllerSignal{id: relayPrefix + hex.EncodeToString(random), target: rule.Device, incoming: make(chan Signal, 8), auditAck: make(chan struct{}, 1), done: make(chan struct{})}
	hdr := http.Header{"Authorization": {"Bearer " + token}}
	socket, _, err := websocket.DefaultDialer.DialContext(ctx, stream.ControllerSignalURL(server), hdr)
	if err != nil {
		return nil, err
	}
	s.conn = socket
	s.conn.SetReadLimit(512 << 10)
	_ = s.conn.SetReadDeadline(time.Now().Add(65 * time.Second))
	s.conn.SetPingHandler(func(data string) error {
		_ = s.conn.SetReadDeadline(time.Now().Add(65 * time.Second))
		return socket.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(5*time.Second))
	})
	go s.read()
	success := false
	defer func() {
		if !success {
			_ = s.conn.Close()
		}
	}()
	if _, err := s.next(ctx, "ws.ready"); err != nil {
		return nil, err
	}

	transport, err := s.connect(ctx, server, token, kind, rule)
	if err != nil {
		return nil, err
	}
	success = true
	wrapped := &signaledTransport{Transport: transport, signal: s, done: make(chan struct{})}
	go func() {
		select {
		case <-transport.Done():
			select {
			case <-s.done:
			case <-time.After(150 * time.Millisecond):
			}
		case <-s.done:
		}
		_ = wrapped.Close()
		close(wrapped.done)
	}()
	return wrapped, nil
}

func (s *controllerSignal) connect(ctx context.Context, server, token, kind string, rule Rule) (Transport, error) {
	switch kind {
	case "quic.offer":
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			return nil, err
		}
		req := offer{Rule: &rule, Token: hex.EncodeToString(secret[:])}
		if err := s.send(kind, req); err != nil {
			return nil, err
		}
		answer, err := s.answer(ctx, "quic.answer")
		if err != nil {
			return nil, err
		}
		return ConnectQUIC(ctx, answer.Endpoints, answer.Fingerprint, req.Token)
	case "rtc.offer":
		servers, err := iceconfig.Fetch(ctx, server, token)
		if err != nil {
			servers = iceconfig.Fallback()
		}
		pc, err := newForwardPeer(servers)
		if err != nil {
			return nil, err
		}
		success := false
		defer func() {
			if !success {
				_ = pc.Close()
			}
		}()
		dc, err := pc.CreateDataChannel("pf-reliable", nil)
		if err != nil {
			return nil, err
		}
		wire, open := attachRTC(pc, dc)
		description, err := pc.CreateOffer(nil)
		if err != nil {
			return nil, err
		}
		description, err = gather(ctx, pc, description)
		if err != nil {
			return nil, err
		}
		if err = s.send(kind, offer{Rule: &rule, Description: &description}); err != nil {
			return nil, err
		}
		answer, err := s.answer(ctx, "rtc.answer")
		if err != nil {
			return nil, err
		}
		if answer.Description == nil {
			return nil, ErrProtocol
		}
		if err := pc.SetRemoteDescription(*answer.Description); err != nil {
			return nil, err
		}
		select {
		case <-open:
			mux, err := ConnectMux(ctx, wire)
			success = err == nil
			return mux, err
		case <-wire.done:
			return nil, ErrConnect
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	default:
		if err := s.send(kind, offer{Rule: &rule, Mode: Purpose}); err != nil {
			return nil, err
		}
		if _, err := s.next(ctx, "port_forward.accepted"); err != nil {
			return nil, err
		}
		wire, err := DialRelay(ctx, server, token, s.id, "controller")
		if err != nil {
			return nil, err
		}
		return ConnectMux(ctx, wire)
	}
}

func (s *controllerSignal) answer(ctx context.Context, kind string) (offer, error) {
	msg, err := s.next(ctx, kind)
	if err != nil {
		return offer{}, err
	}
	var answer offer
	if msg.Purpose != Purpose || msg.ProtocolVersion != ProtocolVersion || json.Unmarshal(msg.Payload, &answer) != nil {
		return offer{}, ErrProtocol
	}
	return answer, nil
}

type signaledTransport struct {
	Transport
	signal *controllerSignal
	done   chan struct{}
	once   sync.Once
}

func (t *signaledTransport) Done() <-chan struct{} { return t.done }

func (t *signaledTransport) Close() error {
	t.once.Do(func() {
		_ = t.Transport.Close()
		_ = t.signal.conn.Close()
	})
	return nil
}

func auditTransport(transport Transport, action string, rule Rule, reason string) {
	if t, ok := transport.(*signaledTransport); ok {
		payload := map[string]any{"action": action, "rule": rule, "reason": reason}
		_ = t.signal.sendBefore("port_forward.audit", payload, time.Now().Add(250*time.Millisecond))
	}
}

func stopTransport(transport Transport, rule Rule, reason string) {
	if t, ok := transport.(*signaledTransport); ok {
		deadline := time.Now().Add(250 * time.Millisecond)
		payload := map[string]any{"action": "port_forward.disable", "rule": rule, "reason": reason}
		if t.signal.sendBefore("port_forward.audit", payload, deadline) == nil {
			timer := time.NewTimer(time.Until(deadline))
			defer timer.Stop()
			select {
			case <-t.signal.auditAck:
			case <-t.signal.done:
			case <-timer.C:
			}
		}
	}
	_ = transport.Close()
}
