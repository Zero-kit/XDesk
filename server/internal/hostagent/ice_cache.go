package hostagent

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/iceconfig"

	"github.com/pion/webrtc/v4"
)

const (
	iceCacheTTL          = 10 * time.Minute
	iceCacheRefreshAfter = 5 * time.Minute
	iceColdStartTimeout  = 1500 * time.Millisecond
)

type iceCache struct {
	mu         sync.RWMutex
	servers    []webrtc.ICEServer
	fetched    time.Time
	refreshing atomic.Bool
}

func (c *iceCache) snapshot() []webrtc.ICEServer {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]webrtc.ICEServer, len(c.servers))
	copy(out, c.servers)
	return out
}

func (c *iceCache) startBackgroundRefresh(ctx context.Context, serverURL, token string) {
	c.triggerAsyncRefresh(ctx, serverURL, token)
	go func() {
		ticker := time.NewTicker(iceCacheRefreshAfter)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				c.triggerAsyncRefresh(ctx, serverURL, token)
			}
		}
	}()
}

func (c *iceCache) triggerAsyncRefresh(parent context.Context, serverURL, token string) {
	if !c.refreshing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer c.refreshing.Store(false)
		bgCtx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		c.refresh(bgCtx, serverURL, token)
	}()
}

func (c *iceCache) ensureFresh(ctx context.Context, serverURL, token string) {
	c.mu.RLock()
	empty := len(c.servers) == 0
	age := time.Since(c.fetched)
	c.mu.RUnlock()

	if empty {
		coldCtx, cancel := context.WithTimeout(ctx, iceColdStartTimeout)
		defer cancel()
		c.refresh(coldCtx, serverURL, token)
		return
	}
	if age > iceCacheRefreshAfter {
		c.triggerAsyncRefresh(context.Background(), serverURL, token)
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
