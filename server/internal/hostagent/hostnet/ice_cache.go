// Package hostnet owns host network discovery, ICE configuration and UDP lifetimes.
package hostnet

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"xdesk/server/internal/iceconfig"

	"github.com/pion/webrtc/v4"
)

const (
	iceCacheTTL          = 10 * time.Minute
	iceCacheRefreshAfter = 5 * time.Minute
	iceColdStartTimeout  = 1500 * time.Millisecond
	iceProbeTimeout      = 250 * time.Millisecond
)

type ICECache struct {
	mu         sync.RWMutex
	servers    []webrtc.ICEServer
	fetched    time.Time
	refreshing chan struct{}
}

// Embedded TURN usernames carry the login-limited expiry before the
// session ID and base username. Static usernames follow the cache TTL.
func turnCredentialExpired(server webrtc.ICEServer, now time.Time) bool {
	stamp, rest, ok := strings.Cut(server.Username, ":")
	if !ok || len(stamp) != 10 {
		return false
	}
	session, user, ok := strings.Cut(rest, ":")
	if !ok || session == "" || user == "" {
		return false
	}
	expires, err := strconv.ParseInt(stamp, 10, 64)
	return err == nil && now.Unix() >= expires
}

func (c *ICECache) Snapshot() []webrtc.ICEServer {
	c.mu.RLock()
	defer c.mu.RUnlock()
	now := time.Now()
	if now.Sub(c.fetched) >= iceCacheTTL {
		// STUN discovery can continue even when the credential service
		// is down. Never pass stale TURN entries to the allocator.
		return iceconfig.DirectOnly(c.servers)
	}
	out := make([]webrtc.ICEServer, 0, len(c.servers))
	for _, server := range c.servers {
		if turnCredentialExpired(server, now) {
			out = append(out, iceconfig.DirectOnly([]webrtc.ICEServer{server})...)
			continue
		}
		server.URLs = slices.Clone(server.URLs)
		out = append(out, server)
	}
	return out
}

func (c *ICECache) StartBackgroundRefresh(ctx context.Context, serverURL, token string) {
	c.RefreshIfDue(ctx, serverURL, token, false)
	go func() {
		ticker := time.NewTicker(iceCacheRefreshAfter)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				c.RefreshIfDue(ctx, serverURL, token, true)
			}
		}
	}()
}

// Share one request between signaling, QUIC and WebRTC. Cold WebRTC offers
// and expired WebRTC offers may wait briefly for STUN/TURN.
func (c *ICECache) RefreshIfDue(parent context.Context, serverURL, token string, force bool) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	age := now.Sub(c.fetched)
	expired := age >= iceCacheTTL || slices.ContainsFunc(c.servers, func(server webrtc.ICEServer) bool {
		return turnCredentialExpired(server, now)
	})
	if !force && !expired && age < iceCacheRefreshAfter {
		return nil
	}
	if c.refreshing == nil {
		c.refreshing = make(chan struct{})
		go c.refresh(parent, serverURL, token)
	}
	// A deployment without STUN or TURN returns a valid empty server list.
	if expired {
		return c.refreshing
	}
	return nil
}

func (c *ICECache) Prefetch(serverURL, token string) <-chan struct{} {
	// A shared lookup can outlive a transport attempt. Fetch sets its own deadline.
	return c.RefreshIfDue(context.Background(), serverURL, token, false)
}

func (c *ICECache) EnsureFresh(ctx context.Context, serverURL, token string, probe bool) {
	if ctx.Err() != nil {
		return
	}
	if ready := c.Prefetch(serverURL, token); ready != nil {
		if probe && c.hasDiscovery() {
			// This direct-only probe can use cached STUN while TURN renews.
			return
		}
		// A background direct probe can already try LAN candidates. A
		// foreground offer may require TURN, so retain its longer budget.
		budget := iceColdStartTimeout
		if probe {
			budget = iceProbeTimeout
		}
		timer := time.NewTimer(budget)
		defer timer.Stop()
		select {
		case <-ready:
		case <-ctx.Done():
		case <-timer.C:
		}
	}
}

func (c *ICECache) hasDiscovery() bool {
	c.mu.RLock()
	// Refresh replaces the entire list. Parse the immutable URLs outside the lock.
	servers := c.servers
	c.mu.RUnlock()
	return iceconfig.HasDiscovery(servers)
}

func (c *ICECache) refresh(ctx context.Context, serverURL, token string) {
	fresh, err := iceconfig.Fetch(ctx, serverURL, token)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		c.servers = fresh
		c.fetched = time.Now()
	}
	// Publish the snapshot and wake all waiters under the same lock.
	close(c.refreshing)
	c.refreshing = nil
}
