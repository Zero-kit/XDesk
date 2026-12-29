package portforward

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"time"
)

const (
	maxDeviceConnections = 256
	maxRuleConnections   = 64
	MaxHostSessions      = 128
	openTimeout          = 10 * time.Second
)

// Host owns policy and socket lifetimes for one controlled device. It must be
// shared across transports and controller sessions to enforce device limits.
type Host struct {
	mu       sync.Mutex
	policy   Policy
	sessions map[*Session]struct{}
	active   int
	resolver resolver
	dial     func(context.Context, string, string) (net.Conn, error)
}

func NewHost(policy Policy) *Host {
	return &Host{policy: policy, sessions: make(map[*Session]struct{}), resolver: net.DefaultResolver, dial: (&net.Dialer{}).DialContext}
}

// Apply replaces the live policy and closes affected sockets before returning.
// The master remote control switch is applied by passing false for remoteAllowed.
func (h *Host) Apply(policy Policy, remoteAllowed bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	policy.enabled = policy.enabled && remoteAllowed
	h.policy = policy
	for session := range h.sessions {
		if !policy.enabled {
			session.closeLocked()
			session.report(policyEvent{revoked: true})
			continue
		}
		for connection := range session.connections {
			if connection.target.IsValid() && !policy.allows(connection.target) {
				connection.closeLocked()
				if connection.conn != nil {
					session.report(policyEvent{rule: connection.rule, host: connection.name, port: connection.target.Port(),
						ip: connection.target.Addr(), reason: "policy_changed", protocol: connection.protocol})
				}
			}
		}
	}
}

type policyEventsKey struct{}

type policyEvent struct {
	revoked                      bool
	rule, host, reason, protocol string
	port                         uint16
	ip                           netip.Addr
}

type sessionRuleKey struct{}

type sessionRule struct {
	id, protocol string
}

type Session struct {
	rule        sessionRule
	notify      func(policyEvent)
	host        *Host
	ctx         context.Context
	cancel      context.CancelFunc
	connections map[*Target]struct{}
	byRule      map[string]int
	eventMu     sync.Mutex
	events      []policyEvent
	reporting   bool
	revoked     bool
}

// Begin is called only after the signaling layer authenticates the controller
// and confirms device ownership. The caller's context bounds the session.
func (h *Host) Begin(ctx context.Context) (*Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.policy.enabled {
		return nil, ErrDisabled
	}
	if ctx.Err() != nil {
		return nil, ErrRevoked
	}
	if len(h.sessions) >= MaxHostSessions {
		return nil, ErrLimit
	}
	ctx, cancel := context.WithCancel(ctx)
	notify, _ := ctx.Value(policyEventsKey{}).(func(policyEvent))
	rule, _ := ctx.Value(sessionRuleKey{}).(sessionRule)
	session := &Session{rule: rule, notify: notify, host: h, ctx: ctx, cancel: cancel, connections: make(map[*Target]struct{}), byRule: make(map[string]int)}
	h.sessions[session] = struct{}{}
	context.AfterFunc(ctx, session.Close)
	return session, nil
}

func (s *Session) report(event policyEvent) {
	if s.notify == nil {
		return
	}
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	// A slow signaling link cannot hold the policy lock or accumulate
	// unlimited advisory events. Reserve room for the final revocation.
	if s.revoked || (!event.revoked && len(s.events) >= maxDeviceConnections) {
		return
	}
	s.revoked = event.revoked
	s.events = append(s.events, event)
	if !s.reporting {
		s.reporting = true
		go s.drainEvents()
	}
}

func (s *Session) drainEvents() {
	for {
		s.eventMu.Lock()
		if len(s.events) == 0 {
			s.events = nil
			s.reporting = false
			s.eventMu.Unlock()
			return
		}
		event := s.events[0]
		s.events[0] = policyEvent{}
		s.events = s.events[1:]
		s.eventMu.Unlock()
		s.notify(event)
	}
}

func (s *Session) Done() <-chan struct{} { return s.ctx.Done() }

func (s *Session) Close() {
	s.host.mu.Lock()
	defer s.host.mu.Unlock()
	s.closeLocked()
}

func (s *Session) closeLocked() {
	s.cancel()
	delete(s.host.sessions, s)
	for connection := range s.connections {
		connection.closeLocked()
	}
}

// Target is an established socket tracked against the IP actually
// dialed. Close releases the connection slot and may be called concurrently.
type Target struct {
	name     string
	protocol string
	session  *Session
	rule     string
	target   netip.AddrPort
	conn     net.Conn
	cancel   context.CancelFunc
}

func (t *Target) Close() error {
	h := t.session.host
	h.mu.Lock()
	defer h.mu.Unlock()
	t.closeLocked()
	return nil
}

func (t *Target) closeLocked() {
	s := t.session
	if _, tracked := s.connections[t]; !tracked {
		return
	}
	t.cancel()
	if t.conn != nil {
		_ = t.conn.Close()
	}
	delete(s.connections, t)
	s.byRule[t.rule]--
	if s.byRule[t.rule] == 0 {
		delete(s.byRule, t.rule)
	}
	s.host.active--
}

func (t *Target) Conn() net.Conn          { return t.conn }
func (t *Target) Address() netip.AddrPort { return t.target }

func (s *Session) Open(ctx context.Context, rule, host string, port uint16) (*Target, error) {
	return s.open(ctx, rule, host, port, ProtocolTCP)
}

func (s *Session) OpenUDP(ctx context.Context, rule, host string, port uint16) (*Target, error) {
	return s.open(ctx, rule, host, port, ProtocolUDP)
}

func (s *Session) open(ctx context.Context, rule, host string, port uint16, protocol string) (*Target, error) {
	if s.rule.id != "" && (rule != s.rule.id || protocol != s.rule.protocol) {
		return nil, ErrProtocol
	}
	h := s.host
	h.mu.Lock()
	if s.ctx.Err() != nil {
		h.mu.Unlock()
		return nil, ErrRevoked
	}
	if !h.policy.allowsPort(port) {
		s.report(policyEvent{rule: rule, host: host, port: port, reason: "target_port_denied", protocol: protocol})
		h.mu.Unlock()
		return nil, ErrDenied
	}
	if h.active >= maxDeviceConnections || s.byRule[rule] >= maxRuleConnections {
		h.mu.Unlock()
		return nil, ErrLimit
	}
	openCtx, cancel := context.WithTimeout(s.ctx, openTimeout)
	connection := &Target{session: s, rule: rule, name: host, protocol: protocol, cancel: cancel}
	s.connections[connection] = struct{}{}
	s.byRule[rule]++
	h.active++
	h.mu.Unlock()

	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	target, err := connection.open(openCtx, host, port)
	if err != nil {
		_ = connection.Close()
		var denied *TargetError
		if errors.As(err, &denied) && errors.Is(err, ErrDenied) {
			s.report(policyEvent{rule: rule, host: host, port: port, ip: denied.IP, reason: "target_address_denied", protocol: protocol})
		}
	}
	return target, err
}

func (t *Target) open(ctx context.Context, host string, port uint16) (*Target, error) {
	s := t.session
	h := s.host
	openError := func() error {
		if s.ctx.Err() != nil {
			return ErrRevoked
		}
		return connectError(ctx.Err())
	}
	if ctx.Err() != nil {
		return nil, openError()
	}
	addrs, err := resolve(ctx, h.resolver, host)
	if ctx.Err() != nil {
		return nil, openError()
	}
	if err != nil {
		return nil, err
	}
	var denied netip.Addr
	var connectErr error
	for _, addr := range addrs {
		destination := netip.AddrPortFrom(addr.Unmap(), port)
		h.mu.Lock()
		if ctx.Err() != nil {
			h.mu.Unlock()
			return nil, openError()
		}
		if !h.policy.allows(destination) {
			h.mu.Unlock()
			denied = addr
			continue
		}
		// Make an in-flight dial visible to policy updates as well as open sockets.
		t.target = destination
		h.mu.Unlock()

		conn, err := h.dial(ctx, t.protocol, destination.String())
		if socket, ok := conn.(*net.UDPConn); err == nil && ok {
			err = configureUDP(socket)
		}
		h.mu.Lock()
		if _, tracked := s.connections[t]; !tracked || ctx.Err() != nil || !h.policy.allows(destination) {
			revoked := s.ctx.Err() != nil
			denied := !h.policy.allows(destination)
			h.mu.Unlock()
			if conn != nil {
				_ = conn.Close()
			}
			if revoked {
				return nil, ErrRevoked
			}
			if denied {
				return nil, &TargetError{Kind: ErrDenied, IP: addr}
			}
			return nil, connectError(ctx.Err())
		}
		if err == nil {
			t.conn = conn
			h.mu.Unlock()
			return t, nil
		}
		t.target = netip.AddrPort{}
		h.mu.Unlock()
		connectErr = connectError(err)
	}
	if connectErr != nil {
		return nil, connectErr
	}
	return nil, &TargetError{Kind: ErrDenied, IP: denied}
}

func connectError(err error) error {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return ErrRefused
	}
	var networkError net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &networkError) && networkError.Timeout() {
		return ErrTimeout
	}
	return ErrConnect
}
