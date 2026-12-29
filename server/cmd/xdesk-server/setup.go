package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"strings"

	"xdesk/server/internal/store"
)

// A fresh start with an empty database replaces a generated setup key. A
// configured key is never echoed, and neither kind is persisted in SQLite.
func prepareSetupToken(st *store.Store, configured string, logf func(string, ...any)) (*[32]byte, error) {
	count, err := st.CountUsers()
	if err != nil || count > 0 {
		return nil, err
	}
	// Older installations seeded open registration even before the first
	// account. A populated deployment keeps its administrator's decision.
	if err = st.SetSetting("registration_open", "false"); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(configured)
	if configured != "" && (len(token) < 24 || len(token) > 256 || strings.ContainsAny(token, "\r\n")) {
		return nil, errors.New("XDESK_SETUP_TOKEN must contain 24–256 bytes on a single line")
	}
	if token == "" {
		token = rand.Text()
		logf("[setup] First administrator setup token (private, single use): %s", token)
	}
	sum := sha256.Sum256([]byte(token))
	return &sum, nil
}

func (s *Server) canRegister(setupToken string) bool {
	digest := s.setupDigest.Load()
	if setupToken != "" {
		if digest == nil || len(setupToken) > 256 {
			return false
		}
		got := sha256.Sum256([]byte(setupToken))
		return subtle.ConstantTimeCompare(got[:], digest[:]) == 1
	}
	if digest != nil {
		return false
	}
	open, err := s.store.GetSetting("registration_open", "false")
	return err == nil && open == "true"
}
