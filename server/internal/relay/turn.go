package relay

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/logging"
	"github.com/pion/turn/v4"
)

const (
	defaultRelayMinPort uint16 = 49152
	defaultRelayMaxPort uint16 = 49252
	dnsCacheTTL                = 5 * time.Minute
)

type dnsCacheEntry struct {
	ip      net.IP
	expires time.Time
}

type dynamicRelayGenerator struct {
	mu      sync.RWMutex
	relayIP net.IP
	minPort uint16
	maxPort uint16
	address string
}

func (g *dynamicRelayGenerator) GetIP() net.IP {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.relayIP == nil {
		return nil
	}
	return append(net.IP(nil), g.relayIP...)
}

func (g *dynamicRelayGenerator) SetIP(ip net.IP) {
	v4 := ip.To4()
	if v4 == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.relayIP = append(net.IP(nil), v4...)
}

func (g *dynamicRelayGenerator) portRangeGenerator() *turn.RelayAddressGeneratorPortRange {
	return &turn.RelayAddressGeneratorPortRange{
		RelayAddress: g.GetIP(),
		MinPort:      g.minPort,
		MaxPort:      g.maxPort,
		Address:      g.address,
	}
}

func (g *dynamicRelayGenerator) Validate() error {
	return g.portRangeGenerator().Validate()
}

func (g *dynamicRelayGenerator) AllocatePacketConn(network string, requestedPort int) (net.PacketConn, net.Addr, error) {
	gen := g.portRangeGenerator()
	if err := gen.Validate(); err != nil {
		return nil, nil, err
	}
	return gen.AllocatePacketConn(network, requestedPort)
}

func (g *dynamicRelayGenerator) AllocateConn(network string, requestedPort int) (net.Conn, net.Addr, error) {
	gen := g.portRangeGenerator()
	if err := gen.Validate(); err != nil {
		return nil, nil, err
	}
	return gen.AllocateConn(network, requestedPort)
}

// RelayServer wraps the embedded pion/turn server with dynamic relay IP updates.
type RelayServer struct {
	server        *turn.Server
	gen           *dynamicRelayGenerator
	fixedIP       bool
	mu            sync.Mutex
	hasClientHost bool
	dnsCache      map[string]dnsCacheEntry
	minPort       uint16
	maxPort       uint16
}

// Start launches a lightweight embedded STUN + TURN server on UDP addr (e.g. ":3478").
// Credentials and login sessions are checked for each authenticated TURN request.
func Start(addr, publicIP, realm string, minPort, maxPort uint16, credsFn func() (username, password string), sessionValid func(string) bool, listeners ...net.Listener) (*RelayServer, error) {
	if credsFn == nil || sessionValid == nil {
		return nil, fmt.Errorf("embedded TURN requires a login session validator")
	}
	if addr == "" {
		addr = ":3478"
	}
	if realm == "" {
		realm = "xdesk.local"
	}
	if minPort == 0 || maxPort == 0 || maxPort < minPort {
		minPort = defaultRelayMinPort
		maxPort = defaultRelayMaxPort
	}

	udpConn, err := net.ListenPacket("udp4", addr)
	if err != nil {
		return nil, fmt.Errorf("listen udp %s: %w", addr, err)
	}

	fixedIP := false
	relayIP := net.ParseIP(strings.TrimSpace(publicIP)).To4()
	if relayIP != nil {
		fixedIP = true
	} else {
		relayIP = detectOutboundIPv4()
	}

	gen := &dynamicRelayGenerator{
		relayIP: append(net.IP(nil), relayIP...),
		minPort: minPort,
		maxPort: maxPort,
		address: "0.0.0.0",
	}

	listenerConfigs := make([]turn.ListenerConfig, 0, len(listeners))
	for _, listener := range listeners {
		listenerConfigs = append(listenerConfigs, turn.ListenerConfig{
			Listener: listener, RelayAddressGenerator: gen, PermissionHandler: allowTURNPeerIP,
		})
	}

	srv, err := turn.NewServer(turn.ServerConfig{
		Realm:           realm,
		ListenerConfigs: listenerConfigs,
		LoggerFactory:   logging.NewDefaultLoggerFactory(),
		AuthHandler: func(username, rlm string, srcAddr net.Addr) ([]byte, bool) {
			u, p := credsFn()
			if u == "" || p == "" {
				return nil, false
			}
			expStr, rest, _ := strings.Cut(username, ":")
			session, base, ok := strings.Cut(rest, ":")
			if !ok || session == "" || base != u {
				return nil, false
			}
			exp, err := strconv.ParseInt(expStr, 10, 64)
			if err != nil || time.Now().Unix() >= exp || !sessionValid(session) {
				return nil, false
			}
			pass := computeTURNHMAC(p, username)
			return turn.GenerateAuthKey(username, rlm, pass), true
		},
		PacketConnConfigs: []turn.PacketConnConfig{
			{
				PacketConn:            udpConn,
				RelayAddressGenerator: gen,
				PermissionHandler:     allowTURNPeerIP,
			},
		},
	})
	if err != nil {
		_ = udpConn.Close()
		return nil, err
	}

	log.Printf("[turn] embedded STUN/TURN listening on udp %s (relay_ip=%s, ports=%d-%d, realm=%s)", addr, relayIP.String(), minPort, maxPort, realm)
	return &RelayServer{
		server:   srv,
		gen:      gen,
		fixedIP:  fixedIP,
		dnsCache: make(map[string]dnsCacheEntry),
		minPort:  minPort,
		maxPort:  maxPort,
	}, nil
}

// Close shuts down the underlying embedded TURN server.
func (s *RelayServer) Close() error {
	if s == nil || s.server == nil {
		return nil
	}
	return s.server.Close()
}

// CurrentRelayIP returns the currently active IPv4 RelayAddress.
func (s *RelayServer) CurrentRelayIP() string {
	if s == nil || s.gen == nil {
		return ""
	}
	if ip := s.gen.GetIP(); ip != nil {
		return ip.String()
	}
	return ""
}

// PortRange returns the configured UDP relay allocation port bounds.
func (s *RelayServer) PortRange() (uint16, uint16) {
	if s == nil {
		return defaultRelayMinPort, defaultRelayMaxPort
	}
	return s.minPort, s.maxPort
}

// UpdateHost updates the relay IP from the server host used by connecting clients,
// unless an explicit static public IP was configured.
func (s *RelayServer) UpdateHost(host string) {
	if s == nil || s.fixedIP {
		return
	}
	clean := strings.Trim(strings.TrimSpace(host), "[]")
	if clean == "" {
		return
	}

	ip := s.resolveHostIPv4(clean)
	if ip == nil {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	cur := s.gen.GetIP()
	if ip.IsLoopback() {
		if s.hasClientHost {
			return
		}
		if cur != nil && !cur.IsLoopback() && !isBenchmarkRange(cur) {
			return
		}
		ip = net.IPv4(127, 0, 0, 1)
	} else {
		s.hasClientHost = true
	}

	if cur != nil && cur.Equal(ip) {
		return
	}
	s.gen.SetIP(ip)
	log.Printf("[turn] relay_ip updated to %s (from client host %q)", ip.String(), clean)
}

// ResetDynamicIP forgets the prior configured host when auto-detection is restored.
func (s *RelayServer) ResetDynamicIP() {
	if s == nil || s.fixedIP {
		return
	}
	ip := detectOutboundIPv4()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hasClientHost = false
	clear(s.dnsCache)
	s.gen.SetIP(ip)
}

func (s *RelayServer) resolveHostIPv4(host string) net.IP {
	if strings.EqualFold(host, "localhost") {
		return net.IPv4(127, 0, 0, 1)
	}
	if parsed := net.ParseIP(host); parsed != nil {
		return parsed.To4()
	}

	now := time.Now()
	s.mu.Lock()
	if entry, ok := s.dnsCache[host]; ok && now.Before(entry.expires) {
		s.mu.Unlock()
		return append(net.IP(nil), entry.ip...)
	}
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil {
		return nil
	}
	var resolved net.IP
	for _, candidate := range ips {
		if v4 := candidate.To4(); v4 != nil {
			resolved = append(net.IP(nil), v4...)
			break
		}
	}
	if resolved == nil {
		return nil
	}

	s.mu.Lock()
	s.dnsCache[host] = dnsCacheEntry{
		ip:      append(net.IP(nil), resolved...),
		expires: now.Add(dnsCacheTTL),
	}
	s.mu.Unlock()
	return resolved
}

func isBenchmarkRange(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	// 198.18.0.0/15 (often used by virtual TUN/proxy interfaces)
	return v4[0] == 198 && (v4[1] == 18 || v4[1] == 19)
}

func detectOutboundIPv4() net.IP {
	if conn, err := net.Dial("udp4", "8.8.8.8:80"); err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP.To4() != nil {
			return addr.IP.To4()
		}
	}
	if ifaces, err := net.Interfaces(); err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := iface.Addrs()
			for _, a := range addrs {
				if ipNet, ok := a.(*net.IPNet); ok {
					if v4 := ipNet.IP.To4(); v4 != nil && !v4.IsLoopback() {
						return v4
					}
				}
			}
		}
	}
	return net.ParseIP("127.0.0.1")
}

// allowTURNPeerIP blocks TURN relay permissions to loopback, link-local (including cloud metadata),
// unspecified, and multicast targets. When XDESK_TURN_DENY_PRIVATE=true (recommended for public cloud
// deployments), RFC1918 private and CGNAT ranges are also blocked to prevent VPC SSRF.
func allowTURNPeerIP(_ net.Addr, peerIP net.IP) bool {
	if peerIP == nil {
		return false
	}
	if peerIP.IsUnspecified() || peerIP.IsLoopback() || peerIP.IsLinkLocalUnicast() || peerIP.IsLinkLocalMulticast() || peerIP.IsMulticast() {
		return false
	}
	v4 := peerIP.To4()
	if v4 != nil && (v4[0] == 0 || v4[0] == 198 && (v4[1] == 18 || v4[1] == 19)) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("XDESK_TURN_DENY_PRIVATE")), "true") {
		if peerIP.IsPrivate() {
			return false
		}
		if v4 != nil && v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return false // CGNAT 100.64.0.0/10
		}
	}
	return true
}

func computeTURNHMAC(secret, username string) string {
	mac := hmac.New(sha1.New, []byte(secret))
	_, _ = mac.Write([]byte(username))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// IssueTempCredentials creates a time-limited RFC 8489 TURN REST credential pair.
func IssueTempCredentials(baseUser, secret, session string, expires time.Time) (username, password string) {
	if baseUser == "" || secret == "" || session == "" || strings.Contains(session, ":") {
		return "", ""
	}
	username = fmt.Sprintf("%d:%s:%s", expires.Unix(), session, baseUser)
	password = computeTURNHMAC(secret, username)
	return username, password
}
