package qstream

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"xdesk/server/internal/stream"

	"github.com/pion/stun/v3"
	"github.com/quic-go/quic-go"
)

const (
	ALPN      = "xdesk-quic-v1"
	CodecH264 = 1
	CodecH265 = 2
	CodecAV1  = 3

	MsgAuth   = 0x01
	MsgAuthOK = 0x02
	MsgCtrl   = 0x03
	MsgInput  = 0x04
	MsgOpus   = 0x05
)

func QUICConfig() *quic.Config {
	return &quic.Config{
		EnableDatagrams:                true,
		KeepAlivePeriod:                5 * time.Second,
		MaxIdleTimeout:                 20 * time.Second,
		HandshakeIdleTimeout:           4 * time.Second,
		MaxIncomingStreams:             16,
		MaxIncomingUniStreams:          1024,
		InitialStreamReceiveWindow:     1 * 1024 * 1024,
		MaxStreamReceiveWindow:         4 * 1024 * 1024,
		InitialConnectionReceiveWindow: 2 * 1024 * 1024,
		MaxConnectionReceiveWindow:     8 * 1024 * 1024,
	}
}

func GeneratePinnedCert() (tls.Certificate, string, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		return tls.Certificate{}, "", err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		NotBefore:             time.Now().Add(-5 * time.Minute),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	sum := sha256.Sum256(der)
	cert := tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}
	return cert, hex.EncodeToString(sum[:]), nil
}

func ClientTLSConfig(expectedSHA256 string) *tls.Config {
	want, _ := hex.DecodeString(strings.TrimSpace(expectedSHA256))
	return &tls.Config{
		InsecureSkipVerify: true,
		NextProtos:         []string{ALPN},
		MinVersion:         tls.VersionTLS13,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 || len(want) != sha256.Size {
				return errors.New("missing peer certificate")
			}
			sum := sha256.Sum256(rawCerts[0])
			if subtle.ConstantTimeCompare(sum[:], want) != 1 {
				return errors.New("peer certificate fingerprint mismatch")
			}
			return nil
		},
	}
}

func ServerTLSConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{ALPN},
		MinVersion:   tls.VersionTLS13,
	}
}

// DiscoverEndpoints collects all active LAN IPv4 addresses plus a quick STUN server-reflexive endpoint.
func DiscoverEndpoints(udpConn *net.UDPConn, stunURLs []string) []string {
	if udpConn == nil {
		return nil
	}
	localUDP, ok := udpConn.LocalAddr().(*net.UDPAddr)
	if !ok || localUDP.Port <= 0 {
		return nil
	}
	port := localUDP.Port

	seen := make(map[string]struct{})
	var endpoints []string
	add := func(addr string) {
		if addr == "" {
			return
		}
		if _, exists := seen[addr]; !exists {
			seen[addr] = struct{}{}
			endpoints = append(endpoints, addr)
		}
	}

	if ifaces, err := net.Interfaces(); err == nil {
		for _, iface := range ifaces {
			if (iface.Flags&net.FlagUp) == 0 || (iface.Flags&net.FlagLoopback) != 0 {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok {
					continue
				}
				ip4 := ipNet.IP.To4()
				if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
					continue
				}
				add(fmt.Sprintf("%s:%d", ip4.String(), port))
			}
		}
	}

	for _, raw := range stunURLs {
		if !strings.HasPrefix(strings.ToLower(raw), "stun:") {
			continue
		}
		hostPort := strings.TrimPrefix(raw, "stun:")
		hostPort = strings.TrimPrefix(hostPort, "STUN:")
		if idx := strings.Index(hostPort, "?"); idx >= 0 {
			hostPort = hostPort[:idx]
		}
		raddr, err := net.ResolveUDPAddr("udp4", hostPort)
		if err != nil {
			continue
		}
		msg, err := stun.Build(stun.TransactionID, stun.BindingRequest)
		if err != nil {
			continue
		}
		_ = udpConn.SetReadDeadline(time.Now().Add(350 * time.Millisecond))
		_, _ = udpConn.WriteToUDP(msg.Raw, raddr)
		buf := make([]byte, 1500)
		n, _, err := udpConn.ReadFromUDP(buf)
		_ = udpConn.SetReadDeadline(time.Time{})
		if err != nil || n <= 0 {
			continue
		}
		resp := &stun.Message{Raw: buf[:n]}
		if resp.Decode() == nil && resp.TransactionID == msg.TransactionID {
			var xorAddr stun.XORMappedAddress
			if xorAddr.GetFrom(resp) == nil && xorAddr.IP != nil {
				add(fmt.Sprintf("%s:%d", xorAddr.IP.String(), xorAddr.Port))
				break
			}
		}
	}

	if len(endpoints) == 0 {
		add(fmt.Sprintf("127.0.0.1:%d", port))
	}
	return endpoints
}

var framedBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 64*1024)
		return &b
	},
}

func WriteFramed(w io.Writer, msgType byte, payload []byte) error {
	need := 5 + len(payload)
	bp := framedBufPool.Get().(*[]byte)
	buf := *bp
	if cap(buf) < need {
		buf = make([]byte, need)
	} else {
		buf = buf[:need]
	}
	buf[0] = msgType
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(payload)))
	copy(buf[5:], payload)
	_, err := w.Write(buf)
	if cap(buf) <= 2*1024*1024 {
		*bp = buf[:0]
		framedBufPool.Put(bp)
	}
	return err
}

func ReadFramed(r io.Reader, maxLen int) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := int(binary.BigEndian.Uint32(hdr[1:5]))
	if n < 0 || n > maxLen {
		return 0, nil, fmt.Errorf("invalid frame length %d", n)
	}
	if n == 0 {
		return hdr[0], nil, nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, nil, err
	}
	return hdr[0], buf, nil
}

func ContainsIDR(annexB []byte, isHEVC bool) bool {
	i := 0
	n := len(annexB)
	for i+3 < n {
		if annexB[i] == 0x00 && annexB[i+1] == 0x00 {
			sc := 0
			if annexB[i+2] == 0x01 {
				sc = 3
			} else if i+4 < n && annexB[i+2] == 0x00 && annexB[i+3] == 0x01 {
				sc = 4
			}
			if sc > 0 && i+sc < n {
				b := annexB[i+sc]
				if isHEVC {
					nt := (b >> 1) & 0x3F
					if nt >= 16 && nt <= 21 {
						return true
					}
				} else {
					nt := b & 0x1F
					if nt == 5 {
						return true
					}
				}
				i += sc + 1
				continue
			}
		}
		i++
	}
	return false
}

type HostConn struct {
	conn       quic.Connection
	ctrlStream quic.Stream
	ctrlCh     chan []byte
	onCtrl     func([]byte)
	onInput    func([]byte)
	onClose    func()

	audioSeq  atomic.Uint32
	streamMu  sync.Mutex
	curStream quic.SendStream

	ctx        context.Context
	cancel     context.CancelFunc
	closedOnce sync.Once
}

// Cancel blocked stream I/O as well as stream creation during authentication.
func exchangeAuth(ctx context.Context, stream quic.Stream, exchange func() error) error {
	stop := context.AfterFunc(ctx, func() { stream.CancelRead(1); stream.CancelWrite(1) })
	defer stop()
	err := exchange()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func AcceptHost(
	ctx context.Context,
	ln *quic.Listener,
	expectedToken string,
	onCtrl func([]byte),
	onInput func([]byte),
	onClose func(),
) (*HostConn, error) {
	for {
		conn, err := ln.Accept(ctx)
		if err != nil {
			return nil, err
		}
		authCtx, authCancel := context.WithTimeout(ctx, 4*time.Second)
		stream, err := conn.AcceptStream(authCtx)
		if err != nil {
			authCancel()
			_ = conn.CloseWithError(1, "auth timeout")
			continue
		}
		err = exchangeAuth(authCtx, stream, func() error {
			msgType, tok, err := ReadFramed(stream, 4096)
			if err != nil {
				return err
			}
			if msgType != MsgAuth || subtle.ConstantTimeCompare(tok, []byte(expectedToken)) != 1 {
				return errors.New("unauthorized")
			}
			return WriteFramed(stream, MsgAuthOK, nil)
		})
		authCancel()
		if err != nil {
			_ = conn.CloseWithError(1, "unauthorized")
			continue
		}

		hCtx, hCancel := context.WithCancel(context.Background())
		hc := &HostConn{
			conn:       conn,
			ctrlStream: stream,
			ctrlCh:     make(chan []byte, 64),
			onCtrl:     onCtrl,
			onInput:    onInput,
			onClose:    onClose,
			ctx:        hCtx,
			cancel:     hCancel,
		}
		go hc.ctrlWriteLoop()
		go hc.ctrlReadLoop()
		go hc.datagramReadLoop()
		return hc, nil
	}
}

const MaxVideoFrameSize = stream.MaxVideoFrameSize

func (hc *HostConn) WriteVideoFrame(annexB []byte, isHEVC bool) error {
	codec := byte(CodecH264)
	if isHEVC {
		codec = CodecH265
	}
	return hc.WriteVideoFrameCodec(annexB, codec, ContainsIDR(annexB, isHEVC))
}

func (hc *HostConn) WriteVideoFrameCodec(annexB []byte, codec byte, isIDR bool) error {
	if len(annexB) > MaxVideoFrameSize {
		return fmt.Errorf("video frame exceeds %d bytes", MaxVideoFrameSize)
	}
	if len(annexB) == 0 {
		return nil
	}
	hc.streamMu.Lock()
	defer hc.streamMu.Unlock()

	if hc.ctx.Err() != nil {
		return hc.ctx.Err()
	}

	if hc.curStream == nil || isIDR {
		if hc.curStream != nil {
			hc.curStream.CancelWrite(0)
			hc.curStream = nil
		}
		s, err := hc.conn.OpenUniStream()
		if err != nil {
			return err
		}
		hc.curStream = s
	}

	if err := WriteFramed(hc.curStream, codec, annexB); err != nil {
		hc.curStream.CancelWrite(0)
		hc.curStream = nil
		return err
	}
	return nil
}

func (hc *HostConn) SendCtrl(payload []byte) {
	if len(payload) == 0 {
		return
	}
	cp := append([]byte(nil), payload...)
	select {
	case <-hc.ctx.Done():
	case hc.ctrlCh <- cp:
	default:
	}
}

func (hc *HostConn) ctrlWriteLoop() {
	for {
		select {
		case <-hc.ctx.Done():
			return
		case msg := <-hc.ctrlCh:
			if err := WriteFramed(hc.ctrlStream, MsgCtrl, msg); err != nil {
				hc.Close()
				return
			}
		}
	}
}

func (hc *HostConn) ctrlReadLoop() {
	for {
		msgType, payload, err := ReadFramed(hc.ctrlStream, 1<<20)
		if err != nil {
			hc.Close()
			return
		}
		switch msgType {
		case MsgCtrl:
			if hc.onCtrl != nil {
				hc.onCtrl(payload)
			}
		case MsgInput:
			if hc.onInput != nil {
				hc.onInput(payload)
			}
		}
	}
}

func (hc *HostConn) datagramReadLoop() {
	for {
		pkt, err := hc.conn.ReceiveDatagram(hc.ctx)
		if err != nil {
			return
		}
		if hc.onInput != nil && len(pkt) > 0 {
			hc.onInput(pkt)
		}
	}
}

func (hc *HostConn) Close() {
	notify := false
	hc.closedOnce.Do(func() {
		notify = true
		hc.cancel()
		// Unblock a flow-controlled Write before waiting for streamMu.
		_ = hc.conn.CloseWithError(0, "closed")
		hc.streamMu.Lock()
		if hc.curStream != nil {
			hc.curStream.CancelWrite(0)
			hc.curStream = nil
		}
		hc.streamMu.Unlock()
	})
	// Peer teardown may call Close again. Never invoke it under sync.Once.
	if notify && hc.onClose != nil {
		hc.onClose()
	}
}

type ClientConn struct {
	conn           quic.Connection
	ctrlStream     quic.Stream
	ctrlWriteMu    sync.Mutex
	onVideo        func(frame []byte, codec string)
	onCtrl         func([]byte)
	onDisconnect   func(error)
	latestStreamID atomic.Uint64

	activeMu   sync.Mutex
	activeRecv quic.ReceiveStream

	ctx        context.Context
	cancel     context.CancelFunc
	closedOnce sync.Once
}

func DialHappyEyeballs(
	ctx context.Context,
	endpoints []string,
	certSHA256, authToken string,
	onVideo func(frame []byte, codec string),
	onAudio func(uint16, []byte),
	onCtrl func([]byte),
	onDisconnect func(error),
) (*ClientConn, error) {
	if len(endpoints) == 0 {
		return nil, errors.New("no QUIC endpoints")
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
	var valid int
	for _, ep := range endpoints {
		ep = strings.TrimSpace(ep)
		if ep == "" {
			continue
		}
		valid++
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
	if valid == 0 {
		return nil, errors.New("no valid QUIC endpoints")
	}

	var winner quic.Connection
	var lastErr error
	for i := 0; i < valid; i++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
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
		return nil, lastErr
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
		return nil, err
	}

	cCtx, cCancel := context.WithCancel(context.Background())
	cc := &ClientConn{
		conn:         winner,
		ctrlStream:   stream,
		onVideo:      onVideo,
		onCtrl:       onCtrl,
		onDisconnect: onDisconnect,
		ctx:          cCtx,
		cancel:       cCancel,
	}
	go cc.ctrlReadLoop()
	go cc.acceptVideoLoop()
	if onAudio != nil {
		go cc.receiveAudio(onAudio)
	}
	return cc, nil
}

func (cc *ClientConn) SendCtrl(payload []byte) error {
	cc.ctrlWriteMu.Lock()
	defer cc.ctrlWriteMu.Unlock()
	if cc.ctx.Err() != nil {
		return cc.ctx.Err()
	}
	return WriteFramed(cc.ctrlStream, MsgCtrl, payload)
}

func (cc *ClientConn) SendInput(payload []byte) error {
	if cc.ctx.Err() != nil {
		return cc.ctx.Err()
	}
	if err := cc.conn.SendDatagram(payload); err == nil {
		return nil
	}
	cc.ctrlWriteMu.Lock()
	defer cc.ctrlWriteMu.Unlock()
	return WriteFramed(cc.ctrlStream, MsgInput, payload)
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
		id := cc.latestStreamID.Add(1)
		cc.activeMu.Lock()
		prev := cc.activeRecv
		cc.activeRecv = stream
		cc.activeMu.Unlock()
		if prev != nil {
			prev.CancelRead(0)
		}
		go cc.readVideoStream(id, stream)
	}
}

func (cc *ClientConn) readVideoStream(id uint64, stream quic.ReceiveStream) {
	for {
		codecByte, frame, err := ReadFramed(stream, MaxVideoFrameSize)
		if err != nil {
			return
		}
		if cc.latestStreamID.Load() != id {
			stream.CancelRead(0)
			return
		}
		if cc.onVideo != nil && len(frame) > 0 {
			codec := "H.264"
			switch codecByte {
			case CodecH265:
				codec = "H.265"
			case CodecAV1:
				codec = "AV1"
			}
			cc.onVideo(frame, codec)
		}
	}
}

func (cc *ClientConn) handleDrop(err error) {
	alreadyClosed := cc.ctx.Err() != nil
	fired := false
	cc.closedOnce.Do(func() {
		fired = true
		cc.cancel()
		_ = cc.conn.CloseWithError(0, "disconnected")
	})
	if fired && !alreadyClosed && err != nil && cc.onDisconnect != nil {
		cc.onDisconnect(err)
	}
}

func (cc *ClientConn) Close() {
	cc.closedOnce.Do(func() {
		cc.cancel()
		cc.activeMu.Lock()
		if cc.activeRecv != nil {
			cc.activeRecv.CancelRead(0)
			cc.activeRecv = nil
		}
		cc.activeMu.Unlock()
		_ = cc.conn.CloseWithError(0, "closed")
	})
}

// Opus travels independently of video GOP replacement and reliable control.
// Late datagrams must not be decoded after a more recent Opus frame.
const (
	opusFirst = 0x06
	opusLast  = 0x07
)

func (hc *HostConn) WriteAudio(opus []byte) error {
	if len(opus) == 0 || len(opus) > 1275 {
		return errors.New("invalid Opus packet size")
	}
	seq := hc.audioSeq.Add(1)
	send := func(kind byte, data []byte) error {
		pkt := make([]byte, 5+len(data))
		pkt[0] = kind
		binary.BigEndian.PutUint32(pkt[1:], seq)
		copy(pkt[5:], data)
		return hc.conn.SendDatagram(pkt)
	}
	err := send(MsgOpus, opus)
	var oversized *quic.DatagramTooLargeError
	if !errors.As(err, &oversized) {
		return err
	}
	// At most 638 bytes per half, well below QUIC's minimum path MTU.
	half := len(opus) / 2
	if err = send(opusFirst, opus[:half]); err != nil {
		return err
	}
	return send(opusLast, opus[half:])
}

type audioParts struct {
	seq         uint32
	first, last []byte
}
type audioAssembler [8]audioParts

func (a *audioAssembler) accept(pkt []byte) (uint16, []byte) {
	if len(pkt) <= 5 || len(pkt) > 1280 {
		return 0, nil
	}
	seq := binary.BigEndian.Uint32(pkt[1:])
	if pkt[0] == MsgOpus {
		return uint16(seq), pkt[5:]
	}
	if (pkt[0] != opusFirst && pkt[0] != opusLast) || len(pkt) > 643 {
		return 0, nil
	}
	slot := &a[seq%8]
	if slot.seq != seq {
		*slot = audioParts{seq: seq}
	}
	if pkt[0] == opusFirst {
		slot.first = pkt[5:]
	} else {
		slot.last = pkt[5:]
	}
	if slot.first == nil || slot.last == nil {
		return 0, nil
	}
	data := append(slot.first, slot.last...)
	*slot = audioParts{}
	if len(data) > 1275 {
		return 0, nil
	}
	return uint16(seq), data
}
func (cc *ClientConn) receiveAudio(play func(uint16, []byte)) {
	var parts audioAssembler
	for {
		pkt, err := cc.conn.ReceiveDatagram(cc.ctx)
		if err != nil {
			return
		}
		if seq, data := parts.accept(pkt); data != nil {
			play(seq, data)
		}
	}
}

func (cc *ClientConn) RemoteAddr() string {
	if cc == nil || cc.conn == nil || cc.conn.RemoteAddr() == nil {
		return ""
	}
	return cc.conn.RemoteAddr().String()
}
