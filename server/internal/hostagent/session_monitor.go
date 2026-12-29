package hostagent

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/pion/webrtc/v4"

	"xdesk/server/internal/hostagent/winservice"
)

type monitoredSession struct {
	Peer    string `json:"peer"`
	Session string `json:"session"`
	Source  string `json:"source"`
}

func sessionBadgeActive(slot *peerSlot) bool {
	// peersMu protects attachment. The peer's connection pointer is immutable
	// after attachment and Pion exposes its connection state atomically.
	return slot.ctx.Err() == nil && slot.peer != nil && !slot.peer.headless &&
		!slot.peer.standby.Load() && !slot.peer.probing.Load() &&
		(slot.peer.pc == nil || slot.peer.pc.ConnectionState() == webrtc.PeerConnectionStateConnected)
}

func (a *Agent) startSessionMonitor() func() {
	noop := func() {}
	if a.cfg.SessionSettings == "" {
		return noop
	}
	dir := filepath.Dir(a.cfg.SessionSettings)
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return noop
	}
	token := hex.EncodeToString(secret[:])
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return noop
	}
	path := filepath.Join(dir, "host-sessions.json")
	err = winservice.WithSessionUser(func() error {
		descriptor, err := winservice.CreateSessionDescriptor(dir)
		if err != nil {
			return err
		}
		defer os.Remove(descriptor.Name())
		writeErr := json.NewEncoder(descriptor).Encode(map[string]string{"addr": listener.Addr().String(), "token": token})
		closeErr := descriptor.Close()
		if writeErr != nil || closeErr != nil {
			return errors.Join(writeErr, closeErr)
		}
		return os.Rename(descriptor.Name(), path)
	})
	if err != nil {
		listener.Close()
		return noop
	}
	server := &http.Server{
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       2 * time.Second,
		WriteTimeout:      2 * time.Second,
		MaxHeaderBytes:    4096,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			a.monitorSessions(w, r)
		}),
	}
	go server.Serve(listener)
	return func() {
		_ = server.Close()
		_ = winservice.WithSessionUser(func() error { return os.Remove(path) })
	}
}

func (a *Agent) monitorSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Path == "/sessions" {
		active := make([]monitoredSession, 0)
		a.peersMu.Lock()
		for _, slot := range a.peers {
			if sessionBadgeActive(slot) {
				active = append(active, monitoredSession{Peer: slot.id, Session: slot.session, Source: slot.source})
			}
		}
		a.peersMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(active)
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/disconnect" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var request monitoredSession
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&request) != nil || request.Peer == "" || request.Session == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	a.peersMu.Lock()
	slot := a.peers[request.Peer]
	valid := slot != nil && slot.session == request.Session && slot.ctx.Err() == nil && slot.peer != nil && !slot.peer.headless
	var closed []*peerSlot
	if valid {
		// Cancel while the slot is still current so a late frame cannot keep it active.
		closed = append(closed, slot)
		if previous := slot.previous; previous != nil && a.peers[previous.id] == previous {
			closed = append(closed, previous)
		}
		for _, candidate := range a.peers {
			if candidate.previous == slot {
				closed = append(closed, candidate)
			}
		}
		for _, peer := range closed {
			peer.cancel()
		}
	}
	a.peersMu.Unlock()
	if !valid {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	go func() {
		for i, peer := range closed {
			purpose := ""
			if i > 0 {
				purpose = "transport_cleanup"
			}
			a.sendWS(signalingEnvelope{Type: "host.disconnect", Purpose: purpose, To: peer.id, SessionID: peer.session})
			a.retirePeer(peer)
		}
	}()
	w.WriteHeader(http.StatusNoContent)
}
