package mobilecore

import (
	"context"
	"sync"
	"time"
)

type screenDevice struct{ server, id string }

var screenRegistrations = struct {
	sync.Mutex
	latest map[screenDevice]chan struct{}
}{latest: make(map[screenDevice]chan struct{})}

// Registration uses the same server row across ScreenHost instances. Queue
// it independently of capture teardown, while preserving the order on restart.
func (h *ScreenHost) queueRegistration(ctx context.Context, enabled bool) <-chan error {
	key := screenDevice{server: h.cfg.ServerURL, id: h.cfg.DeviceID}
	done := make(chan struct{})
	result := make(chan error, 1)
	screenRegistrations.Lock()
	previous := screenRegistrations.latest[key]
	screenRegistrations.latest[key] = done
	screenRegistrations.Unlock()
	go func() {
		defer func() {
			screenRegistrations.Lock()
			if screenRegistrations.latest[key] == done {
				delete(screenRegistrations.latest, key)
			}
			close(done)
			screenRegistrations.Unlock()
		}()
		if previous != nil {
			<-previous
		}
		screenRegistrations.Lock()
		latest := screenRegistrations.latest[key] == done
		screenRegistrations.Unlock()
		if !latest {
			result <- context.Canceled
			return
		}
		if err := ctx.Err(); err != nil {
			result <- err
			return
		}
		// Let an in-flight write settle before the next registration. Stopping
		// capture still returns without waiting for this bounded request.
		requestCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		result <- h.registerDevice(requestCtx, enabled)
	}()
	return result
}
