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
		return false, 0, "超时未收到 STUN 回包（请检查 UDP 端口映射与防火墙）"
	}
	rtt := time.Since(start).Milliseconds()
	if rtt < 1 {
		rtt = 1
	}
	if n < 20 {
		return false, rtt, "STUN 回包格式异常"
	}
	msgType := binary.BigEndian.Uint16(buf[0:2])
	if msgType == 0x0101 {
		return true, rtt, ""
	}
	return false, rtt, fmt.Sprintf("非预期 STUN 响应 0x%04x", msgType)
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
		return false, 0, "超时未收到 TURN 回包（请检查 UDP 端口与安全组）"
	}
	rtt := time.Since(start).Milliseconds()
	if rtt < 1 {
		rtt = 1
	}
	if n < 20 {
		return false, rtt, "TURN 回包格式异常"
	}
	msgType := binary.BigEndian.Uint16(buf[0:2])
	// 0x0113 = Allocate Error Response (401 Unauthorized challenge), 0x0103 = Allocate Success.
	if msgType == 0x0113 || msgType == 0x0103 {
		return true, rtt, ""
	}
	return false, rtt, fmt.Sprintf("非预期 TURN 响应 0x%04x", msgType)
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

	stunOK, stunRTT, stunErr := false, int64(0), "未配置 STUN 地址"
	if stunHost != "" && stunPort != "" {
		stunOK, stunRTT, stunErr = probeSTUNBinding(net.JoinHostPort(stunHost, stunPort), 2*time.Second)
	}

	turnOK, turnRTT, turnErr := false, int64(0), "未配置 TURN 地址"
	if turnHost != "" && turnPort != "" {
		turnOK, turnRTT, turnErr = probeTURNAllocate(net.JoinHostPort(turnHost, turnPort), 2*time.Second)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"stun_url":         effSTUN,
		"turn_url":         effTURN,
		"relay_ip":         relayIP,
		"relay_ip_private": isPrivateIPv4Str(relayIP),
		"resolved_ip":      resolvedIP,
		"stun_ok":          stunOK,
		"stun_rtt_ms":      stunRTT,
		"stun_error":       stunErr,
		"turn_ok":          turnOK,
		"turn_rtt_ms":      turnRTT,
		"turn_error":       turnErr,
	})
}
