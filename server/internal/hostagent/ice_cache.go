package hostagent

import (
	"context"
	"errors"
	"sync"
	"time"

	"xdesk/server/internal/iceconfig"

	"github.com/pion/webrtc/v4"
)

type iceCache struct {
	mu      sync.RWMutex
	servers []webrtc.ICEServer
	fetched time.Time
}

func (c *iceCache) snapshot() []webrtc.ICEServer {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]webrtc.ICEServer, len(c.servers))
	copy(out, c.servers)
	return out
}

func (c *iceCache) ensureFresh(ctx context.Context, serverURL, token string) {
	c.mu.RLock()
	stale := len(c.servers) == 0 || time.Since(c.fetched) > 30*time.Second
	c.mu.RUnlock()
	if stale {
		c.refresh(ctx, serverURL, token)
	}
}

func (c *iceCache) refresh(ctx context.Context, serverURL, token string) {
	fresh, err := iceconfig.Fetch(ctx, serverURL, token)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(fresh) > 0 {
		c.servers = fresh
		c.fetched = time.Now()
	} else if errors.Is(err, iceconfig.ErrTransport) && len(c.servers) == 0 {
		c.servers = iceconfig.Fallback()
	}
}
