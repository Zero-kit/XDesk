package portforward

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

var (
	ErrDisabled       = errors.New("port_forward_disabled")
	ErrDenied         = errors.New("port_forward_target_denied")
	ErrResolve        = errors.New("port_forward_dns_failed")
	ErrConnect        = errors.New("port_forward_connect_failed")
	ErrRefused        = errors.New("port_forward_connection_refused")
	ErrTimeout        = errors.New("port_forward_connection_timeout")
	ErrLimit          = errors.New("port_forward_connection_limit")
	ErrRevoked        = errors.New("port_forward_session_revoked")
	ErrSessionExpired = errors.New("port_forward_session_expired")
)

// Settings is safe as a zero value: forwarding is disabled and the address
// policy defaults to the two loopback addresses.
type Settings struct {
	Enabled   bool   `json:"enabled"`
	Addresses string `json:"addresses"`
	CIDRs     string `json:"cidrs"`
	Ports     string `json:"ports"`
}

type portRange struct{ first, last uint16 }

type Policy struct {
	enabled  bool
	networks []netip.Prefix
	ports    []portRange
}

var loopback = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")}
var private = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16")}
var ec2IPv6Metadata = netip.MustParseAddr("fd00:ec2::254")
var ecsMetadata = netip.MustParseAddr("100.100.100.200")

func Compile(settings Settings) (Policy, error) {
	policy := Policy{enabled: settings.Enabled}
	switch settings.Addresses {
	case "", "loopback":
		policy.networks = loopback
	case "lan":
		policy.networks = append(append([]netip.Prefix(nil), loopback...), private...)
	case "custom":
		for _, entry := range strings.Fields(settings.CIDRs) {
			prefix, err := netip.ParsePrefix(entry)
			if err != nil {
				addr, addrErr := netip.ParseAddr(entry)
				if addrErr != nil || addr.Zone() != "" {
					return Policy{}, fmt.Errorf("invalid target IP or CIDR %q", entry)
				}
				addr = addr.Unmap()
				prefix = netip.PrefixFrom(addr, addr.BitLen())
			}
			if prefix.Addr().Is4In6() {
				if prefix.Bits() < 96 {
					return Policy{}, fmt.Errorf("invalid IPv4-mapped CIDR %q", entry)
				}
				prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
			}
			policy.networks = append(policy.networks, prefix.Masked())
		}
		if policy.enabled && len(policy.networks) == 0 {
			return Policy{}, errors.New("custom target allowlist is empty")
		}
	default:
		return Policy{}, errors.New("invalid target address policy")
	}
	if strings.TrimSpace(settings.Ports) != "" {
		for _, entry := range strings.Split(settings.Ports, ",") {
			lo, hi, hasRange := strings.Cut(entry, "-")
			if !hasRange {
				hi = lo
			}
			first, err := parsePort(lo)
			last, lastErr := parsePort(hi)
			if err != nil || lastErr != nil || first > last {
				return Policy{}, fmt.Errorf("invalid target port or range %q", entry)
			}
			policy.ports = append(policy.ports, portRange{first, last})
		}
	}
	return policy, nil
}

func parsePort(s string) (uint16, error) {
	port, err := strconv.ParseUint(strings.TrimSpace(s), 10, 16)
	if err != nil || port == 0 {
		return 0, errors.New("invalid TCP port")
	}
	return uint16(port), nil
}

func (p Policy) allowsPort(port uint16) bool {
	if port == 0 {
		return false
	}
	if len(p.ports) == 0 {
		return true
	}
	for _, allowed := range p.ports {
		if port >= allowed.first && port <= allowed.last {
			return true
		}
	}
	return false
}

func (p Policy) allows(target netip.AddrPort) bool {
	addr := target.Addr().Unmap()
	if !p.enabled || !p.allowsPort(target.Port()) || addr.Zone() != "" || addr.IsUnspecified() ||
		addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr == ec2IPv6Metadata ||
		addr == ecsMetadata || addr == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return false
	}
	for _, allowed := range p.networks {
		if allowed.Contains(addr) {
			return true
		}
	}
	return false
}

// TargetError carries only metadata suitable for status and audit. Errors
// from the resolver and socket are kept out of remote-facing responses.
type TargetError struct {
	Kind error
	IP   netip.Addr
}

func (e *TargetError) Error() string { return e.Kind.Error() }
func (e *TargetError) Unwrap() error { return e.Kind }

type resolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

// CanonicalTargetHost validates an endpoint without contacting DNS. Empty input
// denotes the host's loopback, and the canonical template keeps that shorthand.
func CanonicalTargetHost(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", nil
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return "", ErrResolve
		}
		addr = addr.Unmap()
		if addr == netip.AddrFrom4([4]byte{127, 0, 0, 1}) {
			return "", nil
		}
		return addr.String(), nil
	}
	name := strings.ToLower(strings.TrimSuffix(host, "."))
	if len(name) == 0 || len(name) > 253 {
		return "", ErrResolve
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", ErrResolve
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return "", ErrResolve
			}
		}
	}
	if strings.HasSuffix(host, ".") {
		name += "."
	}
	return name, nil
}

func resolve(ctx context.Context, r resolver, host string) ([]netip.Addr, error) {
	name, err := CanonicalTargetHost(host)
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = "127.0.0.1"
	}
	if addr, err := netip.ParseAddr(name); err == nil {
		return []netip.Addr{addr}, nil
	}
	addrs, err := r.LookupNetIP(ctx, "ip", name)
	if err != nil || len(addrs) == 0 {
		return nil, ErrResolve
	}
	return addrs, nil
}
