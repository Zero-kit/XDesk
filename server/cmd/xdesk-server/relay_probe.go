package main

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"xdesk/server/internal/auth"
)

func stripSchemeHostPort(rawURL, defaultPort string) (host, port string) {
	s := strings.TrimSpace(rawURL)
	if idx := strings.Index(s, ":"); idx >= 0 {
		prefix := strings.ToLower(s[:idx])
		if prefix == "stun" || prefix == "turn" || prefix == "turns" || prefix == "stuns" {
			s = s[idx+1:]
		}
	}
	s = strings.TrimPrefix(s, "//")
	if q := strings.IndexByte(s, '?'); q >= 0 {
		s = s[:q]
	}
	h, p := splitHostPortLoose(s)
	if p == "" {
		p = defaultPort
	}
	return h, p
}

func isPrivateIPv4Str(ipStr string) bool {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	return v4[0] == 10 ||
		v4[0] == 127 ||
		(v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31) ||
		(v4[0] == 192 && v4[1] == 168) ||
		(v4[0] == 169 && v4[1] == 254)
}

func probeSTUNBinding(addr string, timeout time.Duration) (ok bool, rttMs int64, errMsg string) {
	conn, err := net.DialTimeout("udp4", addr, timeout)
	if err != nil {
		return false, 0, err.Error()
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req[0:2], 0x0001) // Binding Request
	binary.BigEndian.PutUint16(req[2:4], 0)
	binary.BigEndian.PutUint32(req[4:8], 0x2112A442)
	_, _ = rand.Read(req[8:20])

	start := time.Now()
	if _, err := conn.Write(req); err != nil {
		return false, 0, err.Error()
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil {
		return false, 0, "stun_timeout"
	}
	rtt := time.Since(start).Milliseconds()
	if rtt < 1 {
		rtt = 1
	}
	if n < 20 {
		return false, rtt, "stun_malformed"
	}
	msgType := binary.BigEndian.Uint16(buf[0:2])
	if msgType == 0x0101 {
		return true, rtt, ""
	}
	return false, rtt, fmt.Sprintf("stun_unexpected:0x%04x", msgType)
}

func probeTURNAllocate(addr string, timeout time.Duration) (ok bool, rttMs int64, errMsg string) {
	conn, err := net.DialTimeout("udp4", addr, timeout)
	if err != nil {
		return false, 0, err.Error()
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	req := make([]byte, 28)
	binary.BigEndian.PutUint16(req[0:2], 0x0003) // Allocate Request
	binary.BigEndian.PutUint16(req[2:4], 8)      // 8-byte attribute
	binary.BigEndian.PutUint32(req[4:8], 0x2112A442)
	_, _ = rand.Read(req[8:20])
	binary.BigEndian.PutUint16(req[20:22], 0x0019) // REQUESTED-TRANSPORT
	binary.BigEndian.PutUint16(req[22:24], 4)
	req[24] = 17 // UDP

	start := time.Now()
	if _, err := conn.Write(req); err != nil {
		return false, 0, err.Error()
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil {
		return false, 0, "turn_timeout"
	}
	rtt := time.Since(start).Milliseconds()
	if rtt < 1 {
		rtt = 1
	}
	if n < 20 {
		return false, rtt, "turn_malformed"
	}
	msgType := binary.BigEndian.Uint16(buf[0:2])
	// 0x0113 = Allocate Error Response (401 Unauthorized challenge), 0x0103 = Allocate Success.
	if msgType == 0x0113 || msgType == 0x0103 {
		return true, rtt, ""
	}
	return false, rtt, fmt.Sprintf("turn_unexpected:0x%04x", msgType)
}

func (s *Server) handleAdminTestRelay(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	if !claims.IsAdmin {
		writeErr(w, http.StatusForbidden, "admin_required")
		return
	}

	effSTUN, effTURN, _, _, _, effPort := s.resolveEffectiveICE(r)
	relayIP := ""
	if s.relay != nil {
		relayIP = s.relay.CurrentRelayIP()
	}

	stunHost, stunPort := stripSchemeHostPort(effSTUN, effPort)
	turnHost, turnPort := stripSchemeHostPort(effTURN, effPort)

	resolvedIP := ""
	if stunHost != "" {
		if ip := net.ParseIP(stunHost); ip != nil {
			resolvedIP = ip.String()
		} else if ips, err := net.LookupIP(stunHost); err == nil {
			for _, ip := range ips {
				if v4 := ip.To4(); v4 != nil {
					resolvedIP = v4.String()
					break
				}
			}
		}
	}

	stunOK, stunRTT, stunErr := false, int64(0), "stun_missing"
	if stunHost != "" && stunPort != "" {
		stunOK, stunRTT, stunErr = probeSTUNBinding(net.JoinHostPort(stunHost, stunPort), 2*time.Second)
	}

	turnOK, turnRTT, turnErr := false, int64(0), "turn_missing"
	if turnHost != "" && turnPort != "" {
		turnOK, turnRTT, turnErr = probeTURNAllocate(net.JoinHostPort(turnHost, turnPort), 2*time.Second)
	}

	stunCode, stunDetail := probeDiagnostic(stunErr, wantsEnglish(r))
	turnCode, turnDetail := probeDiagnostic(turnErr, wantsEnglish(r))
	w.Header().Add("Vary", "Accept-Language")
	writeJSON(w, http.StatusOK, map[string]any{
		"stun_error_code": stunCode, "turn_error_code": turnCode,
		"stun_url":         effSTUN,
		"turn_url":         effTURN,
		"relay_ip":         relayIP,
		"relay_ip_private": isPrivateIPv4Str(relayIP),
		"resolved_ip":      resolvedIP,
		"stun_ok":          stunOK,
		"stun_rtt_ms":      stunRTT,
		"stun_error":       stunDetail,
		"turn_ok":          turnOK,
		"turn_rtt_ms":      turnRTT,
		"turn_error":       turnDetail,
	})
}
