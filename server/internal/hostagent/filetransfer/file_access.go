package filetransfer

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"xdesk/server/internal/messages"
)

// Each peer's filesystem work, including resumable uploads, belongs to one
// console logon. Never carry an open upload into a different user's session.
type fileAccess struct {
	mu      sync.Mutex
	logon   string
	acquire func() (fileScope, error)
}

type fileScope struct {
	home    string // set only when using a console user's environment
	logon   string
	release func()
	current func() bool
}

var errNoFileUser = errors.New("no_console_user")

func (a *fileAccess) enter(path string) (fileScope, error) {
	acquire := a.acquire
	if acquire == nil {
		acquire = func() (fileScope, error) { return acquireFileScope(false) }
	}
	scope, err := acquire()
	if err != nil {
		return fileScope{}, err
	}
	if scope.logon == "" {
		return scope, nil // normal desktop process
	}
	a.mu.Lock()
	if a.logon == "" {
		a.logon = scope.logon
	}
	match := a.logon == scope.logon
	a.mu.Unlock()
	if !match {
		scope.close()
		return fileScope{}, errNoFileUser
	}
	// Relative paths depend on the service's working directory and per-drive
	// environment. Empty paths and the drive picker are handled explicitly.
	path = strings.TrimSpace(path)
	if path != "" && path != "/" && path != "\\" && !filepath.IsAbs(path) {
		scope.close()
		return fileScope{}, errors.New("folder_invalid")
	}
	return scope, nil
}

func (s fileScope) close() {
	if s.release != nil {
		s.release()
	}
}

// A download can outlive the console logon even with no new control packets.
// Check from an independent goroutine, outside the impersonated OS thread.
func (s fileScope) watch(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.current == nil {
		return ctx, func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.current() {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel
}

func (ps *Session) beginFS(path, reply string) (fileScope, bool) {
	scope, err := ps.fileRecv.access.enter(path)
	if err != nil {
		data, _ := messages.Marshal(map[string]any{"type": reply, "ok": false, "error": err.Error()})
		ps.channel.Reply(data)
	}
	return scope, err == nil
}
