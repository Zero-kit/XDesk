package main

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pion/stun/v3"
	"github.com/pion/turn/v4"
	"xdesk/server/internal/auth"
)

// A connected UDP socket restricts replies to the server being checked.
type probeUDP struct{ net.Conn }

func (c probeUDP) ReadFrom(b []byte) (int, net.Addr, error) {
	n, err := c.Read(b)
	return n, c.RemoteAddr(), err
}

func (c probeUDP) WriteTo(b []byte, _ net.Addr) (int, error) { return c.Write(b) }

type relayProbe struct {
	ip      string
	rtt     int64
	failure string
}

func relayURI(raw, kind string) *stun.URI {
	uri, err := stun.ParseURI(strings.TrimSpace(raw))
	if err != nil || uri.Port <= 0 || uri.Port > 65535 || strings.ContainsAny(uri.Host, " /@") ||
		(uri.Scheme.String() != kind && uri.Scheme.String() != kind+"s") {
		return nil
	}
	return uri
}

func probeRelay(ctx context.Context, kind, address, user, password string) (result relayProbe) {
	if address == "" {
		result.failure = kind + "_missing"
		return
	}
	uri := relayURI(address, kind)
	if uri == nil || (uri.IsSecure() && uri.Proto != stun.ProtoTypeTCP) {
		result.failure = kind + "_address"
		return
	}
	start := time.Now()
	defer func() {
		if ctx.Err() != nil {
			result.failure = kind + "_timeout"
		}
	}()
	// The embedded server and pion/turn client use IPv4. Resolve once under
	// the request deadline and use the connected address for the transaction.
	addr := net.JoinHostPort(uri.Host, strconv.Itoa(uri.Port))
	dialer := &net.Dialer{}
	var conn net.Conn
	var err error
	if uri.IsSecure() {
		secure := &tls.Dialer{NetDialer: dialer, Config: &tls.Config{ServerName: uri.Host, MinVersion: tls.VersionTLS12}}
		conn, err = secure.DialContext(ctx, "tcp4", addr)
	} else {
		conn, err = dialer.DialContext(ctx, uri.Proto.String()+"4", addr)
	}
	if err != nil {
		result.failure = kind + "_connect"
		return
	}
	defer conn.Close()
	if end, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(end)
	}
	peer := conn.RemoteAddr().String()
	result.ip, _, _ = net.SplitHostPort(peer)
	var socket net.PacketConn = probeUDP{conn}
	if uri.Proto == stun.ProtoTypeTCP {
		socket = turn.NewSTUNConn(conn)
	}
	cfg := turn.ClientConfig{Conn: socket, Username: user, Password: password}
	if kind == "turn" {
		cfg.TURNServerAddr = peer
	} else {
		cfg.STUNServerAddr = peer
	}
	client, err := turn.NewClient(&cfg)
	if err != nil {
		result.failure = kind + "_connect"
		return
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() {
		_ = conn.Close()
		client.Close()
	})
	defer stop()
	if err = client.Listen(); err != nil {
		result.failure = kind + "_connect"
		return
	}
	if kind == "turn" {
		// A 401 response is only the initial challenge. Verify the actual
		// credentials and release the temporary relay allocation immediately.
		var allocation net.PacketConn
		allocation, err = client.Allocate()
		if err == nil {
			_ = allocation.Close()
		}
	} else {
		_, err = client.SendBindingRequest()
	}
	if err != nil {
		result.failure = kind + "_failed"
		return
	}
	result.rtt = max(time.Since(start).Milliseconds(), 1)
	return
}

func (s *Server) handleAdminTestRelay(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	if !claims.IsAdmin {
		writeErr(w, http.StatusForbidden, "admin_required")
		return
	}

	effSTUN, effTURN, user, password := s.resolveEffectiveICE(r, s.effectiveICEConfig())
	relayIP := s.relay.CurrentRelayIP()
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	stunResult := make(chan relayProbe, 1)
	go func() { stunResult <- probeRelay(ctx, "stun", effSTUN, "", "") }()
	t := probeRelay(ctx, "turn", effTURN, user, password)
	b := <-stunResult
	resolvedIP := b.ip
	if resolvedIP == "" {
		resolvedIP = t.ip
	}
	ip := net.ParseIP(relayIP)
	stunCode, stunDetail := probeDiagnostic(b.failure, wantsEnglish(r))
	turnCode, turnDetail := probeDiagnostic(t.failure, wantsEnglish(r))
	w.Header().Add("Vary", "Accept-Language")
	writeJSON(w, http.StatusOK, map[string]any{
		"stun_error_code": stunCode, "turn_error_code": turnCode,
		"stun_url":         effSTUN,
		"turn_url":         effTURN,
		"relay_ip":         relayIP,
		"relay_ip_private": ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast(),
		"resolved_ip":      resolvedIP,
		"stun_ok":          b.failure == "",
		"stun_rtt_ms":      b.rtt,
		"stun_error":       stunDetail,
		"turn_ok":          t.failure == "",
		"turn_rtt_ms":      t.rtt,
		"turn_error":       turnDetail,
	})
}
