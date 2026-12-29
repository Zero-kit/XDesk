package display

import (
	"strconv"
	"sync"
	"time"
)

// Operations admits one managed-display request per route. A late completion
// or timeout cannot cancel a newer request, including one for the same panel.
type Operations struct {
	mu      sync.Mutex
	next    uint64
	current *Request
}

type Request struct {
	owner    *Operations
	id, kind string
	refresh  func()
	timer    *time.Timer
}

// Begin only reserves the request. The caller may hold a lifecycle lock and
// must release it before refreshing the UI or writing to the transport.
func (o *Operations) Begin(kind string, refresh func()) *Request {
	switch kind {
	case "display.extend", "display.mode", "display.remove":
	default:
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.current != nil {
		return nil
	}
	o.next++
	o.current = &Request{owner: o, id: strconv.FormatUint(o.next, 10), kind: kind, refresh: refresh}
	return o.current
}

func (r *Request) Packet(displayID uint32, mode Mode) map[string]any {
	return map[string]any{
		"type": r.kind, "id": r.id, "display_id": displayID, "add_display": r.kind == "display.extend",
		"width": mode.Width, "height": mode.Height, "refresh_rate": mode.RefreshRate,
	}
}

func (o *Operations) Pending() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.current == nil {
		return ""
	}
	return o.current.kind
}

// Arm after sending. A synchronous reply may already have completed the request.
func (r *Request) Arm(timeout time.Duration, onTimeout func()) {
	o := r.owner
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.current != r || r.timer != nil {
		return
	}
	r.timer = time.AfterFunc(timeout, func() {
		if r.Finish() && onTimeout != nil {
			onTimeout()
		}
	})
}

func (r *Request) Finish() bool {
	o := r.owner
	o.mu.Lock()
	if o.current != r {
		o.mu.Unlock()
		return false
	}
	o.current = nil
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	o.mu.Unlock()
	if r.refresh != nil {
		r.refresh()
	}
	return true
}

func (o *Operations) Acknowledge(id string) bool {
	o.mu.Lock()
	r := o.current
	o.mu.Unlock()
	return r != nil && r.id == id && r.Finish()
}

func (o *Operations) Cancel() {
	o.mu.Lock()
	r := o.current
	o.mu.Unlock()
	if r != nil {
		r.Finish()
	}
}
