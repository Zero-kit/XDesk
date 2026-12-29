package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"xdesk/server/internal/auth"
	"xdesk/server/internal/relay"
)

func optionalTURNTLSListener(certFile, keyFile, publicHost, address string) (net.Listener, string, error) {
	if certFile == "" && keyFile == "" {
		return nil, "", nil
	}
	host, _ := splitHostPortLoose(publicHost)
	if certFile == "" || keyFile == "" || host == "" {
		return nil, "", fmt.Errorf("certificate, key and public host are required")
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, "", err
	}
	if err := cert.Leaf.VerifyHostname(host); err != nil {
		return nil, "", err
	}
	listener, err := tls.Listen("tcp", address, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		return nil, "", err
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	return listener, "turns:" + net.JoinHostPort(host, port) + "?transport=tcp", nil
}

func (s *Server) handleICE(w http.ResponseWriter, r *http.Request) {
	stunURL, turnURL, turnUser, turnPass := s.resolveEffectiveICE(r, s.effectiveICEConfig())

	iceServers := make([]map[string]any, 0, 3)
	if stunURL != "" {
		iceServers = append(iceServers, map[string]any{"urls": stunURL})
	}
	if turnURL != "" {
		turn := map[string]any{"urls": turnURL}
		if turnUser != "" {
			turn["username"] = turnUser
			turn["credential"] = turnPass
		}
		iceServers = append(iceServers, turn)
	}
	if !s.cfg.DisableEmbeddedTURN && s.turnTLSURL != "" {
		if username, password := s.issueEmbeddedTURNCredentials(r); username != "" {
			iceServers = append(iceServers, map[string]any{"urls": s.turnTLSURL, "username": username, "credential": password})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ice_servers": iceServers,
	})
}

func (s *Server) issueEmbeddedTURNCredentials(r *http.Request) (string, string) {
	claims, ok := auth.FromContext(r.Context())
	if !ok {
		return "", ""
	}
	expires := time.Unix(claims.ExpiresAt, 0)
	if limit := time.Now().Add(12 * time.Hour); expires.After(limit) {
		expires = limit
	}
	baseUser, secret := s.embeddedTURNCredentials()
	return relay.IssueTempCredentials(baseUser, secret, claims.SessionID, expires)
}

func (s *Server) validTURNSession(sessionID string) bool {
	if strings.HasPrefix(sessionID, auth.HostGrantPrefix) {
		return s.store.HostGrantSessionActive(sessionID)
	}
	_, err := s.store.GetSession(sessionID)
	return err == nil
}
