// Package relaywire protects application data on a relay WebSocket.
// Each connection uses a fresh ephemeral P-256 key. A mandatory, out-of-band
// pairing secret authenticates the ephemeral keys independently of signaling.
package relaywire

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"github.com/gorilla/websocket"
	"time"
	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/stream"
)

const (
	Hello       byte = 0x50
	Video       byte = 0x61
	Audio       byte = 0x62
	Control     byte = 0x63
	Input       byte = 0x64
	Bulk        byte = 0x65
	Ordered     byte = 0x66
	Confirm     byte = 0x67
	Feedback    byte = 0x71
	Header           = 10
	Overhead         = Header + 16
	Key              = 1
	Independent      = 2
	Disposable       = 4
)

var ErrProtocol = errors.New("invalid encrypted relay record")

func Valid(b []byte) bool {
	if len(b) == 66 && b[0] == Hello {
		return b[1] == 4
	}
	if len(b) <= Overhead || b[0] < Video || b[0] > Confirm || binary.BigEndian.Uint64(b[2:]) == 0 {
		return false
	}
	if b[0] == Video {
		return b[1] == 0 || b[1] == Key || b[1] == Key|Independent || b[1] == Disposable
	}
	return b[1] == 0
}

type Session struct {
	private    *ecdh.PrivateKey
	host       bool
	send, recv cipher.AEAD
	tx, rx     [7]uint64
	verified   bool
}

func New(host bool) (*Session, error) {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Session{private: k, host: host}, nil
}
func (s *Session) Hello() []byte { return append([]byte{Hello}, s.private.PublicKey().Bytes()...) }
func (s *Session) Accept(peer []byte, id, secret string) error {
	if s.private == nil || id == "" || len(peer) != 66 || peer[0] != Hello || bytes.Equal(peer, s.Hello()) {
		return ErrProtocol
	}
	psk, err := endpointkey.Relay(secret)
	if err != nil {
		return err
	}
	pub, err := ecdh.P256().NewPublicKey(peer[1:])
	if err != nil {
		return ErrProtocol
	}
	shared, err := s.private.ECDH(pub)
	if err != nil {
		return err
	}
	host, controller := s.Hello(), peer
	if !s.host {
		host, controller = controller, host
	}
	salt := sha256.New()
	salt.Write(host)
	salt.Write(controller)
	salt.Write([]byte(id))
	material, err := hkdf.Key(sha256.New, append(shared, psk...), salt.Sum(nil), "XDesk relay v2", 64)
	if err != nil {
		return err
	}
	a, b := material[:32], material[32:]
	if !s.host {
		a, b = b, a
	}
	for dst, key := range map[*cipher.AEAD][]byte{&s.send: a, &s.recv: b} {
		block, err := aes.NewCipher(key)
		if err != nil {
			return err
		}
		*dst, err = cipher.NewGCM(block)
		if err != nil {
			return err
		}
	}
	s.private = nil
	return nil
}

// Only the sender inspects plaintext to pick a queue and drop policy.
func Class(packet []byte) (byte, byte) {
	if len(packet) < 2 {
		return 0, 0
	}
	switch packet[0] {
	case stream.RelayVideo:
		if len(packet) <= stream.RelayVideoHeader {
			return 0, 0
		}
		flags, data := packet[1], packet[stream.RelayVideoHeader:]
		hevc := flags&stream.RelayFlagHEVC != 0
		if flags&stream.RelayFlagAV1 != 0 {
			if flags&stream.RelayFlagKeyframe != 0 && stream.AV1DecoderReady(data) {
				return Video, Key | Independent
			}
		} else if key, _ := stream.AnnexBFrameKind(data, hevc); key && flags&stream.RelayFlagKeyframe != 0 {
			if stream.DecoderAccessUnitReady(data, hevc) {
				return Video, Key | Independent
			}
			return Video, Key
		} else if stream.AnnexBDroppableNonRef(data, hevc) {
			return Video, Disposable
		}
		return Video, 0
	case stream.RelayAudio:
		return Audio, 0
	case stream.RelayInput:
		return Input, 0
	case stream.RelayControl:
		data := packet[1:]
		if stream.IsFileControl(data) {
			return Ordered, 0
		}
		if len(packet) >= 4096 {
			if len(data) > 128<<10 || !bytes.HasPrefix(data, []byte(`{"type":"cursor.image"`)) {
				return Bulk, 0
			}
		} else if bytes.Contains(data, []byte(`"clipboard.`)) {
			var msg struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &msg) == nil && (msg.Type == "clipboard.text" || bytes.HasPrefix([]byte(msg.Type), []byte("clipboard.image."))) {
				return Bulk, 0
			}
		}
		return Control, 0
	}
	return 0, 0
}

// Each lane has a distinct nonce space. A busy relay may reorder lanes
// and drop video, while all other records are strictly sequential.
func nonce(header []byte) []byte {
	var iv [12]byte
	iv[0] = header[0]
	copy(iv[4:], header[2:Header])
	return iv[:]
}
func (s *Session) seal(lane, flags byte, data []byte) ([]byte, error) {
	if lane < Video || lane > Confirm || s.send == nil {
		return nil, ErrProtocol
	}
	i := lane - Video
	if s.tx[i] == ^uint64(0) {
		return nil, ErrProtocol
	}
	s.tx[i]++
	b := make([]byte, Header, len(data)+Overhead)
	b[0], b[1] = lane, flags
	binary.BigEndian.PutUint64(b[2:], s.tx[i])
	return s.send.Seal(b, nonce(b), data, b), nil
}
func (s *Session) Seal(data []byte) ([]byte, error) {
	if !s.verified {
		return nil, ErrProtocol
	}
	lane, flags := Class(data)
	return s.seal(lane, flags, data)
}
func (s *Session) Proof() ([]byte, error) {
	if s.tx[Confirm-Video] != 0 {
		return nil, ErrProtocol
	}
	return s.seal(Confirm, 0, []byte{1})
}
func (s *Session) open(b []byte, proof bool) ([]byte, error) {
	if proof == s.verified || s.recv == nil || !Valid(b) || b[0] == Hello || (b[0] == Confirm) != proof {
		return nil, ErrProtocol
	}
	i := b[0] - Video
	seq := binary.BigEndian.Uint64(b[2:])
	if seq <= s.rx[i] || (b[0] != Video && seq != s.rx[i]+1) {
		return nil, ErrProtocol
	}
	data, err := s.recv.Open(nil, nonce(b), b[Header:], b[:Header])
	if err != nil {
		return nil, ErrProtocol
	}
	if !proof && (len(data) < 2 || data[0] < 1 || data[0] > 4) {
		return nil, ErrProtocol
	}
	s.rx[i] = seq
	return data, nil
}
func (s *Session) Verify(b []byte) error {
	d, err := s.open(b, true)
	if err != nil || !bytes.Equal(d, []byte{1}) {
		return ErrProtocol
	}
	s.verified = true
	return nil
}
func (s *Session) Open(b []byte) ([]byte, error) { return s.open(b, false) }

// Conn owns one reader and one writer, just like a Gorilla connection.
type Conn struct {
	*websocket.Conn
	session *Session
	read    func() (int, []byte, error)
}

func Connect(ctx context.Context, c *websocket.Conn, id string, host bool, secret string) (*Conn, error) {
	if !endpointkey.Valid(secret) {
		return nil, endpointkey.ErrPairing
	}
	s, err := New(host)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	deadline := time.Now().Add(30 * time.Second)
	c.SetReadLimit(128)
	c.SetReadDeadline(deadline)
	c.SetWriteDeadline(deadline)
	exchange := func(out []byte) ([]byte, error) {
		if err := c.WriteMessage(websocket.BinaryMessage, out); err != nil {
			return nil, err
		}
		kind, in, err := c.ReadMessage()
		if err != nil {
			return nil, err
		}
		if kind != websocket.BinaryMessage {
			return nil, ErrProtocol
		}
		return in, nil
	}
	peer, err := exchange(s.Hello())
	if err != nil {
		return nil, err
	}
	if err = s.Accept(peer, id, secret); err != nil {
		return nil, err
	}
	proof, err := s.Proof()
	if err != nil {
		return nil, err
	}
	peer, err = exchange(proof)
	if err != nil {
		return nil, err
	}
	if err = s.Verify(peer); err != nil {
		return nil, err
	}
	c.SetWriteDeadline(time.Time{})
	c.SetReadDeadline(time.Time{})
	limit := stream.MaxVideoFrameSize + stream.RelayVideoHeader
	if host {
		limit = 1 << 20
	}
	c.SetReadLimit(int64(limit + Overhead))
	return &Conn{c, s, stream.NewWSReader(c)}, nil
}
func (c *Conn) WriteMessage(kind int, b []byte) error {
	if kind != websocket.BinaryMessage {
		return ErrProtocol
	}
	out, err := c.session.Seal(b)
	if err != nil {
		return err
	}
	return c.Conn.WriteMessage(kind, out)
}
func (c *Conn) ReadMessage() (int, []byte, error) {
	kind, data, err := c.read()
	if err != nil {
		return 0, nil, err
	}
	if kind != websocket.BinaryMessage {
		return 0, nil, ErrProtocol
	}
	if c.session.host && len(data) == 2 && data[0] == Feedback {
		switch stream.RelayRefresh(data[1]) {
		case stream.RelayCongested:
			return kind, []byte("\x03{\"type\":\"keyframe.req\",\"relay_congested\":true}"), nil
		case stream.RelayRetry:
			return kind, []byte("\x03{\"type\":\"keyframe.req\"}"), nil
		}
	}
	plain, err := c.session.Open(data)
	return kind, plain, err
}
