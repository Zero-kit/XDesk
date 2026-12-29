package qstream

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"

	"xdesk/server/internal/stream"
)

type ClientConn struct {
	conn            quic.Connection
	ctrlStream      quic.Stream
	ctrlWriteMu     sync.Mutex
	ctrlWriteErr    error
	onVideo         func(frame []byte, codec string, hdr10 bool)
	onCtrl          func([]byte)
	onDisconnect    func(error)
	latestStreamID  atomic.Uint64
	minStreamID     atomic.Uint64
	perFrameStream  bool
	videoCallbackMu sync.Mutex

	activeMu      sync.Mutex
	activeRecv    quic.ReceiveStream
	activeStreams map[uint64]quic.ReceiveStream
	reorder       frameReorderQueue

	ctx        context.Context
	cancel     context.CancelFunc
	closedOnce sync.Once
}

// ClientOptions configures negotiated transport options prior to starting the
// video accept loop so no early frames race with mode initialization.
type ClientOptions struct {
	PerFrameStream bool
}

func DialHappyEyeballs(
	ctx context.Context,
	endpoints []string,
	certSHA256, authToken string,
	onVideo func(frame []byte, codec string, hdr10 bool),
	onAudio func(uint16, []byte),
	onCtrl func([]byte),
	onDisconnect func(error),
) (*ClientConn, error) {
	return DialHappyEyeballsWithOptions(ctx, endpoints, certSHA256, authToken, ClientOptions{}, onVideo, onAudio, onCtrl, onDisconnect)
}

func DialHappyEyeballsWithOptions(
	ctx context.Context,
	endpoints []string,
	certSHA256, authToken string,
	opts ClientOptions,
	onVideo func(frame []byte, codec string, hdr10 bool),
	onAudio func(uint16, []byte),
	onCtrl func([]byte),
	onDisconnect func(error),
) (*ClientConn, error) {
	conn, stream, err := DialAuthenticated(ctx, endpoints, certSHA256, authToken)
	if err != nil {
		return nil, err
	}

	cCtx, cCancel := context.WithCancel(context.Background())
	cc := &ClientConn{
		conn:         conn,
		ctrlStream:   stream,
		onVideo:      onVideo,
		onCtrl:       onCtrl,
		onDisconnect: onDisconnect,
		ctx:          cCtx,
		cancel:       cCancel,
	}
	cc.perFrameStream = opts.PerFrameStream
	go cc.ctrlReadLoop()
	go cc.acceptVideoLoop()
	if onAudio != nil {
		go cc.receiveAudio(onAudio)
	}
	return cc, nil
}

// Only numeric endpoints are exchanged. Skip proxy addresses and duplicate
// interfaces before allocating a UDP socket for each dial.
func dialEndpoints(endpoints []string) []string {
	seen := make(map[netip.AddrPort]struct{}, len(endpoints))
	var out []string
	for _, raw := range endpoints {
		ep, err := netip.ParseAddrPort(strings.TrimSpace(raw))
		if err != nil || ep.Port() == 0 || ep.Addr().Zone() != "" {
			continue
		}
		ep = netip.AddrPortFrom(ep.Addr().Unmap(), ep.Port())
		if _, exists := seen[ep]; exists {
			continue
		}
		if !usableIP(net.IP(ep.Addr().AsSlice())) && !ep.Addr().IsLoopback() {
			continue
		}
		seen[ep] = struct{}{}
		out = append(out, ep.String())
	}
	return out
}

// DialAuthenticated opens the session's first bidirectional stream for
// authentication. Callers own that stream and the connection on success.
func DialAuthenticated(ctx context.Context, endpoints []string, certSHA256, authToken string) (quic.Connection, quic.Stream, error) {
	if len(endpoints) == 0 {
		return nil, nil, errors.New("no QUIC endpoints")
	}
	endpoints = dialEndpoints(endpoints)
	if len(endpoints) == 0 {
		return nil, nil, errors.New("no valid QUIC endpoints")
	}

	tlsCfg := ClientTLSConfig(certSHA256)
	qCfg := QUICConfig()

	dialCtx, dialCancel := context.WithCancel(ctx)
	defer dialCancel()

	type dialRes struct {
		conn quic.Connection
		err  error
	}
	ch := make(chan dialRes)
	for _, ep := range endpoints {
		go func(addr string) {
			c, err := quic.DialAddr(dialCtx, addr, tlsCfg, qCfg)
			select {
			case ch <- dialRes{conn: c, err: err}:
			case <-dialCtx.Done():
				if c != nil {
					_ = c.CloseWithError(0, "superseded")
				}
			}
		}(ep)
	}
	var winner quic.Connection
	var lastErr error
	for range endpoints {
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case res := <-ch:
			if res.conn != nil {
				if winner == nil {
					winner = res.conn
					dialCancel()
				} else {
					_ = res.conn.CloseWithError(0, "superseded")
				}
			} else if res.err != nil {
				lastErr = res.err
			}
		}
		if winner != nil {
			break
		}
	}
	if winner == nil {
		if lastErr == nil {
			lastErr = errors.New("all QUIC endpoints failed")
		}
		return nil, nil, lastErr
	}

	authCtx, cancelAuth := context.WithTimeout(ctx, 4*time.Second)
	defer cancelAuth()
	stream, err := winner.OpenStreamSync(authCtx)
	if err == nil {
		err = exchangeAuth(authCtx, stream, func() error {
			if err := WriteFramed(stream, MsgAuth, []byte(authToken)); err != nil {
				return err
			}
			msgType, _, err := ReadFramed(stream, 4096)
			if err != nil {
				return err
			}
			if msgType != MsgAuthOK {
				return errors.New("auth rejected")
			}
			return nil
		})
	}
	if err != nil {
		_ = winner.CloseWithError(1, "auth failed")
		return nil, nil, err
	}

	return winner, stream, nil
}

const controlWriteTimeout = 2 * time.Second

// WriteFramed writes the entire length-prefixed record in one call.
// A short write must never leave the next record inside this one's payload.
type controlFrameWriter struct{ io.Writer }

func (w controlFrameWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n != len(p) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}

func (cc *ClientConn) sendReliable(kind byte, payload []byte) error {
	// Spend the same budget while waiting behind another writer. A stalled
	// stream must not cost two more seconds for every queued input report.
	deadline := time.Now().Add(controlWriteTimeout)
	cc.ctrlWriteMu.Lock()
	if err := cc.ctx.Err(); err != nil {
		cc.ctrlWriteMu.Unlock()
		return err
	}
	if err := cc.ctrlWriteErr; err != nil {
		cc.ctrlWriteMu.Unlock()
		return err
	}
	err := cc.ctrlStream.SetWriteDeadline(deadline)
	if err == nil {
		err = WriteFramed(controlFrameWriter{cc.ctrlStream}, kind, payload)
	}
	// Poison the stream before unlocking, then run teardown outside the lock.
	// Each successful write leaves its deadline for the next write to replace.
	cc.ctrlWriteErr = err
	cc.ctrlWriteMu.Unlock()
	if err != nil {
		cc.handleDrop(err)
	}
	return err
}

func (cc *ClientConn) SendCtrl(payload []byte) error {
	return cc.sendReliable(MsgCtrl, payload)
}

func (cc *ClientConn) SendInput(payload []byte) error {
	if cc.ctx.Err() != nil {
		return cc.ctx.Err()
	}
	if err := cc.conn.SendDatagram(payload); err == nil {
		return nil
	}
	return cc.sendReliable(MsgInput, payload)
}

func (cc *ClientConn) ctrlReadLoop() {
	for {
		msgType, payload, err := ReadFramed(cc.ctrlStream, 1<<20)
		if err != nil {
			cc.handleDrop(err)
			return
		}
		if msgType == MsgCtrl && cc.onCtrl != nil {
			cc.onCtrl(payload)
		}
	}
}

func (cc *ClientConn) acceptVideoLoop() {
	for {
		stream, err := cc.conn.AcceptUniStream(cc.ctx)
		if err != nil {
			cc.handleDrop(err)
			return
		}
		if cc.activateVideoStream(stream) {
			go cc.readVideoStream(uint64(stream.StreamID()), stream)
		}
	}
}

func (cc *ClientConn) activateVideoStream(stream quic.ReceiveStream) bool {
	id := uint64(stream.StreamID())
	if cc.perFrameStream {
		cc.activeMu.Lock()
		if cc.ctx.Err() != nil {
			cc.activeMu.Unlock()
			stream.CancelRead(0)
			return false
		}
		latest := cc.latestStreamID.Load()
		if latest > id+perFrameStreamWindow || id < cc.minStreamID.Load() {
			cc.activeMu.Unlock()
			stream.CancelRead(0)
			return false
		}
		if cc.activeStreams == nil {
			cc.activeStreams = make(map[uint64]quic.ReceiveStream)
		}
		cc.activeStreams[id] = stream
		var toCancel []quic.ReceiveStream
		if id > latest {
			cc.latestStreamID.Store(id)
			for prevID, prevStream := range cc.activeStreams {
				if id > prevID+perFrameStreamWindow {
					toCancel = append(toCancel, prevStream)
					delete(cc.activeStreams, prevID)
				}
			}
		}
		cc.activeMu.Unlock()
		for _, s := range toCancel {
			s.CancelRead(0)
		}
		return true
	}
	cc.activeMu.Lock()
	if cc.ctx.Err() != nil || (cc.activeRecv != nil && id <= cc.latestStreamID.Load()) {
		cc.activeMu.Unlock()
		stream.CancelRead(0)
		return false
	}
	prev := cc.activeRecv
	cc.activeRecv = stream
	cc.latestStreamID.Store(id)
	cc.activeMu.Unlock()
	if prev != nil {
		prev.CancelRead(0)
	}
	return true
}

func (cc *ClientConn) cancelOlderStreams(id uint64) {
	cc.activeMu.Lock()
	if id > cc.minStreamID.Load() {
		cc.minStreamID.Store(id)
	}
	var toCancel []quic.ReceiveStream
	for prevID, prevStream := range cc.activeStreams {
		if prevID < id {
			toCancel = append(toCancel, prevStream)
			delete(cc.activeStreams, prevID)
		}
	}
	cc.activeMu.Unlock()
	for _, s := range toCancel {
		s.CancelRead(0)
	}
}

func isVideoKeyframe(codecByte byte, frame []byte) bool {
	switch codecByte &^ CodecFlagHDR10 {
	case CodecH264:
		return ContainsIDR(frame, false)
	case CodecH265:
		return ContainsIDR(frame, true)
	case CodecAV1:
		return stream.IsAV1Keyframe(frame)
	default:
		return false
	}
}

func (cc *ClientConn) readVideoStream(id uint64, stream quic.ReceiveStream) {
	defer func() {
		if cc.perFrameStream {
			cc.activeMu.Lock()
			if cc.activeStreams[id] == stream {
				delete(cc.activeStreams, id)
			}
			cc.activeMu.Unlock()
		}
	}()
	for {
		codecByte, frame, err := ReadFramed(stream, MaxVideoFrameSize)
		if err != nil {
			return
		}
		perFrame := cc.perFrameStream
		if perFrame {
			if id < cc.minStreamID.Load() || cc.latestStreamID.Load() > id+perFrameStreamWindow {
				stream.CancelRead(0)
				return
			}
		} else if cc.latestStreamID.Load() != id {
			stream.CancelRead(0)
			return
		}
		if cc.onVideo != nil && len(frame) > 0 {
			codec, hdr10 := videoCodec(codecByte)
			if codec == "" {
				continue
			}
			if perFrame {
				key := isVideoKeyframe(codecByte, frame)
				cc.videoCallbackMu.Lock()
				deliver, expired := cc.reorder.push(
					reorderedFrame{id: id, data: frame, codec: codec, hdr10: hdr10, key: key},
					time.Now(),
					cc.cancelOlderStreams,
					cc.onReorderTimeout,
				)
				for _, f := range deliver {
					cc.onVideo(f.data, f.codec, f.hdr10)
				}
				cc.videoCallbackMu.Unlock()
				if expired {
					cc.requestRecoveryKeyframe()
				}
				continue
			}
			cc.videoCallbackMu.Lock()
			if cc.latestStreamID.Load() == id {
				cc.onVideo(frame, codec, hdr10)
			}
			cc.videoCallbackMu.Unlock()
		}
	}
}

func (cc *ClientConn) onReorderTimeout() {
	if cc.ctx.Err() != nil {
		return
	}
	cc.videoCallbackMu.Lock()
	expired := cc.reorder.flushExpired(time.Now(), cc.cancelOlderStreams)
	cc.videoCallbackMu.Unlock()
	if expired {
		cc.requestRecoveryKeyframe()
	}
}

func (cc *ClientConn) requestRecoveryKeyframe() {
	if cc.ctrlStream != nil && cc.ctx.Err() == nil {
		_ = cc.SendCtrl([]byte(`{"type":"keyframe.req"}`))
	}
}

func videoCodec(flags byte) (string, bool) {
	switch flags &^ CodecFlagHDR10 {
	case CodecH264:
		return "H.264", false
	case CodecH265:
		return "H.265", flags&CodecFlagHDR10 != 0
	case CodecAV1:
		return "AV1", false
	default:
		return "", false
	}
}

func (cc *ClientConn) handleDrop(err error) {
	alreadyClosed := cc.ctx.Err() != nil
	fired := false
	cc.closedOnce.Do(func() {
		fired = true
		cc.cancel()
		cc.reorder.close()
		_ = cc.conn.CloseWithError(0, "disconnected")
	})
	if fired && !alreadyClosed && err != nil && cc.onDisconnect != nil {
		// SendCtrl and SendInput may be called with viewer locks held.
		go cc.onDisconnect(err)
	}
}

func (cc *ClientConn) Close() {
	cc.closedOnce.Do(func() {
		cc.cancel()
		cc.reorder.close()
		cc.activeMu.Lock()
		if cc.activeRecv != nil {
			cc.activeRecv.CancelRead(0)
			cc.activeRecv = nil
		}
		for id, s := range cc.activeStreams {
			s.CancelRead(0)
			delete(cc.activeStreams, id)
		}
		cc.activeMu.Unlock()
		_ = cc.conn.CloseWithError(0, "closed")
	})
}

func (cc *ClientConn) RemoteAddr() string {
	if cc == nil || cc.conn == nil || cc.conn.RemoteAddr() == nil {
		return ""
	}
	return cc.conn.RemoteAddr().String()
}
