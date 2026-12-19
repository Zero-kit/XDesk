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
	"strconv"
	"strings"
	"sync"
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
	MsgCtrl    = 0x03
	MsgInput   = 0x04
	MsgOpus    = 0x05
	MsgOpusFEC = 0x08

	MaxVideoFrameSize = stream.MaxVideoFrameSize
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

// DiscoverEndpoints collects active LAN IPv4, public global IPv6, and STUN server-reflexive endpoints.
func DiscoverEndpoints(udpConn *net.UDPConn, stunURLs []string) []string {
	if udpConn == nil {
		return nil
	}
	localUDP, ok := udpConn.LocalAddr().(*net.UDPAddr)
	if !ok || localUDP.Port <= 0 {
		return nil
	}
	port := localUDP.Port
	portStr := strconv.Itoa(port)

	seen := make(map[string]struct{})
	var endpoints []string
	var ipv6Endpoints []string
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
				if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
					continue
				}
				if ip4 := ipNet.IP.To4(); ip4 != nil {
					// Skip virtual proxy/TUN benchmark ranges like 198.18.0.0/15.
					if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
						continue
					}
					add(net.JoinHostPort(ip4.String(), portStr))
				} else if ipNet.IP.IsGlobalUnicast() && !ipNet.IP.IsPrivate() {
					ipv6Endpoints = append(ipv6Endpoints, net.JoinHostPort(ipNet.IP.String(), portStr))
				}
			}
		}
	}
	for _, ep := range ipv6Endpoints {
		add(ep)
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
