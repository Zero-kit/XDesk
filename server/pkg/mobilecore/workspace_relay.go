package mobilecore

import (
	"sync"

	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/relaywire"
)

// WorkspaceRelay bridges Android's short-lived OkHttp socket to the same
// controller session as the streaming clients. The reader runs on OkHttp's
// callback thread and the writer on a coroutine.
type WorkspaceRelay struct {
	mu       sync.Mutex
	session  *relaywire.Session
	sid      string
	key      string
	verified bool
}

func NewWorkspaceRelay(sid, key string) (*WorkspaceRelay, error) {
	if sid == "" || !endpointkey.Valid(key) {
		return nil, relaywire.ErrProtocol
	}
	session, err := relaywire.New(false)
	if err != nil {
		return nil, err
	}
	return &WorkspaceRelay{session: session, sid: sid, key: key}, nil
}

func (r *WorkspaceRelay) Hello() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sid == "" {
		return nil, relaywire.ErrProtocol
	}
	return r.session.Hello(), nil
}

// Handshake returns the proof to send for a peer hello, then no reply once
// the peer proof is verified. Neither direction accepts application data early.
func (r *WorkspaceRelay) Handshake(packet []byte) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.verified {
		return nil, relaywire.ErrProtocol
	}
	if r.sid != "" {
		if err := r.session.Accept(packet, "workspace/"+r.sid, r.key); err != nil {
			return nil, err
		}
		r.sid, r.key = "", ""
		return r.session.Proof()
	}
	if err := r.session.Verify(packet); err != nil {
		return nil, err
	}
	r.verified = true
	return nil, nil
}

func (r *WorkspaceRelay) Seal(packet []byte) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.verified {
		return nil, relaywire.ErrProtocol
	}
	return r.session.Seal(packet)
}

func (r *WorkspaceRelay) Open(packet []byte) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.verified {
		return nil, relaywire.ErrProtocol
	}
	return r.session.Open(packet)
}
