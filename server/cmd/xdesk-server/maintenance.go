package main

import (
	"context"
	"log"
	"time"
)

func (s *Server) runMaintenance(ctx context.Context) {
	// Periodically prune expired sessions (>30d inactive) and old audit logs (>90d or >50k rows).
	const (
		sessionMaxAgeSec = 30 * 24 * 3600
		auditMaxAgeSec   = 90 * 24 * 3600
		auditMaxRows     = 50000
	)
	runPrune := func() {
		sessions, err := s.store.PruneExpiredSessions(sessionMaxAgeSec)
		for _, session := range sessions {
			s.hub.DisconnectSession(session.UserID, session.ID)
			s.wsRelay.DisconnectSession(session.UserID, session.ID)
		}
		if err != nil {
			log.Printf("[maintenance] prune expired sessions: %v", err)
		} else if len(sessions) > 0 {
			log.Printf("[maintenance] pruned %d expired sessions", len(sessions))
		}
		if n, err := s.store.PruneAuditLogs(auditMaxAgeSec, auditMaxRows); err == nil && n > 0 {
			log.Printf("[maintenance] pruned %d old audit log entries", n)
		}
	}
	runPrune()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runPrune()
		}
	}
}
