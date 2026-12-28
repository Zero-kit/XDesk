package portforward

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"sync"
)

const (
	muxReady byte = iota + 1
	muxOpen
	muxResult
	muxData
	muxCredit
	muxFIN
	muxClose
	muxOpenUDP
	muxDatagram
	framePayload = 32 << 10
	creditWindow = 256 << 10
	// A per-frame credit cost prevents a peer from filling the queue with
	// tiny frames while staying under the byte budget.
	minimumCredit = 1024
	// Coalesce only credit returns, never data. Less than 1/32 of the
	// window can be withheld, so a drained receiver cannot stall its peer.
	creditBatch = creditWindow / 32
)

type FrameChannel interface {
	Send([]byte) error
	Receive() ([]byte, error)
	Close() error
}

type Mux struct {
	wire    FrameChannel
	host    *Session
	ctx     context.Context
	cancel  context.CancelFunc
	sendMu  sync.Mutex
	openMu  sync.Mutex
	mu      sync.Mutex
	streams map[uint32]*muxStream
	next    uint32
}

func newMux(wire FrameChannel, host *Session) *Mux {
	ctx, cancel := context.WithCancel(context.Background())
	return &Mux{wire: wire, host: host, ctx: ctx, cancel: cancel, streams: make(map[uint32]*muxStream)}
}

func ConnectMux(ctx context.Context, wire FrameChannel) (*Mux, error) {
	mux := newMux(wire, nil)
	stop := context.AfterFunc(ctx, func() { _ = mux.Close() })
	defer stop()
	frame, err := wire.Receive()
	if err == nil {
		if len(frame) < 5 || frame[0] != muxReady || binary.BigEndian.Uint32(frame[1:5]) != 0 || len(frame) > 5+maxMetadata {
			err = ErrProtocol
		} else {
			err = decodeReady(frame[5:])
		}
	}
	if err != nil {
		_ = mux.Close()
		return nil, err
	}
	go mux.read()
	return mux, nil
}

func ServeMux(ctx context.Context, wire FrameChannel, host *Host) error {
	session, err := host.Begin(ctx)
	mux := newMux(wire, session)
	defer mux.Close()
	stop := context.AfterFunc(ctx, func() { _ = mux.Close() })
	defer stop()
	if session != nil {
		defer session.Close()
		stopSession := context.AfterFunc(session.ctx, func() { _ = mux.Close() })
		defer stopSession()
	}
	if sendErr := mux.send(muxReady, 0, encodeReply(err, forwardVersion)); sendErr != nil {
		return sendErr
	}
	if err != nil {
		// The controller will close after receiving the denial.
		_, _ = wire.Receive()
		return err
	}
	return mux.read()
}

func (m *Mux) Done() <-chan struct{} { return m.ctx.Done() }

func (m *Mux) Close() error {
	m.cancel()
	return m.wire.Close()
}

func (m *Mux) send(kind byte, id uint32, payload []byte) error {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	return m.wire.Send(muxFrame(kind, id, payload))
}

func muxFrame(kind byte, id uint32, payload []byte) []byte {
	msg := make([]byte, 5+len(payload))
	msg[0] = kind
	binary.BigEndian.PutUint32(msg[1:], id)
	copy(msg[5:], payload)
	return msg
}

func (m *Mux) read() error {
	defer m.Close()
	for {
		frame, err := m.wire.Receive()
		if err != nil {
			return err
		}
		if len(frame) < 5 || len(frame) > 5+framePayload {
			return ErrProtocol
		}
		kind, id, payload := frame[0], binary.BigEndian.Uint32(frame[1:5]), frame[5:]
		if id == 0 {
			return ErrProtocol
		}
		m.mu.Lock()
		sub := m.streams[id]
		isOpen := kind == muxOpen || kind == muxOpenUDP
		if isOpen && m.host != nil && sub == nil && id > m.next {
			m.next = id
			if len(m.streams) >= maxDeviceConnections {
				m.mu.Unlock()
				if err := m.send(muxResult, id, encodeResult(ErrLimit)); err != nil {
					return err
				}
				continue
			}
			sub = m.add(id, kind == muxOpenUDP)
			m.mu.Unlock()
			go m.handleOpen(sub, payload)
			continue
		}
		m.mu.Unlock()
		if isOpen {
			return ErrProtocol
		}
		if sub != nil && !sub.receive(kind, payload) {
			return ErrProtocol
		}
	}
}

func (m *Mux) add(id uint32, udp bool) *muxStream {
	capacity := creditWindow / minimumCredit
	if udp {
		capacity = udpQueueSize
	}
	ctx, cancel := context.WithCancel(m.ctx)
	sub := &muxStream{
		mux: m, id: id, udp: udp, ctx: ctx, cancel: cancel, sentCredit: creditWindow, recvCredit: creditWindow,
		writable: make(chan struct{}, 1), packets: make(chan []byte, capacity),
		fin: make(chan struct{}), reply: make(chan error, 1),
	}
	m.streams[id] = sub
	return sub
}

func (m *Mux) handleOpen(sub *muxStream, payload []byte) {
	defer sub.remove()
	var req openRequest
	if len(payload) > maxMetadata || json.Unmarshal(payload, &req) != nil || !req.valid() {
		_ = m.Close()
		return
	}
	open := m.host.Open
	if sub.udp {
		open = m.host.OpenUDP
	}
	target, err := open(sub.ctx, req.Rule, req.Host, req.Port)
	if target != nil {
		defer target.Close()
	}
	if m.send(muxResult, sub.id, encodeResult(err)) != nil || err != nil {
		return
	}
	if sub.udp {
		bridgeTargetUDP(sub.ctx, target.Conn(), sub)
		return
	}
	socket := target.Conn().(*net.TCPConn)
	splice(sub.ctx, socket, sub, func() {
		_ = socket.Close()
		sub.abort()
	})
}

func (m *Mux) Bridge(ctx context.Context, local *net.TCPConn, rule, host string, port uint16, ready func()) error {
	sub, err := m.open(ctx, openRequest{Rule: rule, Host: host, Port: port}, muxOpen)
	if err != nil {
		return err
	}
	defer sub.remove()
	ready()
	stop := context.AfterFunc(ctx, sub.abort)
	defer stop()
	splice(sub.ctx, local, sub, func() {
		_ = local.Close()
		sub.abort()
	})
	return nil
}

func (m *Mux) openUDP(ctx context.Context, req openRequest) (datagramFlow, error) {
	return m.open(ctx, req, muxOpenUDP)
}

func (m *Mux) open(ctx context.Context, req openRequest, kind byte) (*muxStream, error) {
	if !req.valid() {
		return nil, ErrProtocol
	}
	m.openMu.Lock()
	if err := ctx.Err(); err != nil {
		m.openMu.Unlock()
		return nil, err
	}
	m.mu.Lock()
	if len(m.streams) >= maxDeviceConnections || m.next == ^uint32(0) {
		m.mu.Unlock()
		m.openMu.Unlock()
		return nil, ErrLimit
	}
	m.next++
	sub := m.add(m.next, kind == muxOpenUDP)
	m.mu.Unlock()
	// Keep opens ordered, even when multiple local sockets arrive together.
	payload, _ := json.Marshal(req)
	err := m.send(kind, sub.id, payload)
	m.openMu.Unlock()
	if err == nil {
		openCtx, cancel := context.WithTimeout(ctx, openTimeout)
		defer cancel()
		select {
		case err = <-sub.reply:
			if err == nil {
				return sub, nil
			}
		case <-openCtx.Done():
			sub.abort()
			err = openCtx.Err()
		case <-sub.ctx.Done():
			err = ErrOffline
		}
	}
	sub.remove()
	return nil, err
}

type muxStream struct {
	mux            *Mux
	id             uint32
	udp            bool
	ctx            context.Context
	cancel         context.CancelFunc
	mu             sync.Mutex
	sentCredit     int
	recvCredit     int
	writable       chan struct{}
	packets        chan []byte
	fin            chan struct{}
	reply          chan error
	finReceived    bool
	resultReceived bool
	datagramError  error
	// Only the splice reader accesses the current packet.
	packet        []byte
	packetCost    int
	pendingCredit int
}

func (s *muxStream) remove() {
	s.cancel()
	s.mux.mu.Lock()
	delete(s.mux.streams, s.id)
	s.mux.mu.Unlock()
}

func (s *muxStream) abort() {
	s.closeWithResult(nil)
}

func (s *muxStream) closeWithResult(payload []byte) {
	s.mu.Lock()
	closed := s.ctx.Err() != nil
	s.cancel()
	s.mu.Unlock()
	if !closed {
		_ = s.mux.send(muxClose, s.id, payload)
	}
}

func (s *muxStream) receive(kind byte, payload []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return true
	}
	switch kind {
	case muxResult:
		if s.mux.host != nil || s.resultReceived || len(payload) > maxMetadata {
			return false
		}
		s.resultReceived = true
		s.reply <- decodeResult(payload)
	case muxDatagram:
		if !s.udp || (s.mux.host == nil && !s.resultReceived) {
			return false
		}
		select {
		case s.packets <- payload:
		default: // A slow UDP receiver must leave the other streams runnable.
		}
	case muxData:
		if s.udp {
			return false
		}
		cost := max(len(payload), minimumCredit)
		if s.finReceived || len(payload) == 0 || cost > s.recvCredit {
			return false
		}
		s.recvCredit -= cost
		select {
		case s.packets <- payload:
		default:
			return false
		}
	case muxCredit:
		if s.udp || len(payload) != 4 {
			return false
		}
		credit := int(binary.BigEndian.Uint32(payload))
		if credit <= 0 || credit > creditWindow-s.sentCredit {
			return false
		}
		s.sentCredit += credit
		select {
		case s.writable <- struct{}{}:
		default:
		}
	case muxFIN:
		if s.udp || len(payload) != 0 || s.finReceived {
			return false
		}
		s.finReceived = true
		close(s.fin)
	case muxClose:
		if len(payload) != 0 {
			if !s.udp || s.mux.host != nil || !s.resultReceived || len(payload) > maxMetadata {
				return false
			}
			s.datagramError = decodeResult(payload)
			if s.datagramError == nil {
				return false
			}
		}
		s.cancel()
	default:
		return false
	}
	return true
}

func (s *muxStream) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if s.ctx.Err() != nil {
		return 0, s.ctx.Err()
	}
	if len(s.packet) == 0 {
		select {
		case s.packet = <-s.packets:
		case <-s.fin:
			select {
			case s.packet = <-s.packets:
			default:
				return 0, io.EOF
			}
		case <-s.ctx.Done():
			return 0, s.ctx.Err()
		}
		s.packetCost = max(len(s.packet), minimumCredit)
	}
	n := copy(b, s.packet)
	s.packet = s.packet[n:]
	if len(s.packet) == 0 {
		s.packet = nil
		s.pendingCredit += s.packetCost
		if s.pendingCredit < creditBatch {
			return n, nil
		}
		var credit [4]byte
		binary.BigEndian.PutUint32(credit[:], uint32(s.pendingCredit))
		s.mu.Lock()
		s.recvCredit += s.pendingCredit
		s.mu.Unlock()
		s.pendingCredit = 0
		if err := s.mux.send(muxCredit, s.id, credit[:]); err != nil {
			return n, err
		}
	}
	return n, nil
}

func (s *muxStream) Write(b []byte) (int, error) {
	written := 0
	for len(b) > 0 {
		if s.ctx.Err() != nil {
			return written, s.ctx.Err()
		}
		s.mu.Lock()
		n := min(len(b), framePayload, s.sentCredit)
		cost := max(n, minimumCredit)
		if cost > s.sentCredit {
			s.mu.Unlock()
			select {
			case <-s.writable:
				continue
			case <-s.ctx.Done():
				return written, s.ctx.Err()
			}
		}
		s.sentCredit -= cost
		s.mu.Unlock()
		if err := s.mux.send(muxData, s.id, b[:n]); err != nil {
			return written, err
		}
		b = b[n:]
		written += n
	}
	return written, nil
}

func (s *muxStream) CloseWrite() error { return s.mux.send(muxFIN, s.id, nil) }

func (s *muxStream) receiveDatagram() ([]byte, error) {
	select {
	case payload := <-s.packets:
		if s.ctx.Err() == nil {
			return payload, nil
		}
	case <-s.ctx.Done():
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.datagramError != nil {
		return nil, s.datagramError
	}
	return nil, s.ctx.Err()
}

func (s *muxStream) sendDatagram(payload []byte) error {
	m := s.mux
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	if len(payload) > maxUDPDatagram {
		return ErrProtocol
	}
	// Don't queue UDP writes behind a busy wire or block on SCTP backpressure.
	if !m.sendMu.TryLock() {
		return nil
	}
	defer m.sendMu.Unlock()
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	frame := muxFrame(muxDatagram, s.id, payload)
	if wire, ok := m.wire.(*rtcChannel); ok {
		return wire.sendDatagram(frame)
	}
	return m.wire.Send(frame)
}

func (s *muxStream) failDatagrams(err error) {
	s.closeWithResult(encodeResult(err))
}

func (s *muxStream) closeDatagrams() {
	s.abort()
	s.remove()
}
