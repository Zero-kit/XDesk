package hostagent

import (
	"context"
	"encoding/json"
	"image"
	"time"

	"xdesk/server/internal/hostagent/capture"
	hostinput "xdesk/server/internal/hostagent/input"
)

// Called under capLock. Only clients opting in can receive a separate
// cursor layer. In particular a view-only request needs an embedded cursor.
func (ps *peerSession) cursorPreferences(remote, overlay *bool) (bool, bool) {
	draw, layer := ps.remoteCursor, ps.cursorOverlay
	if remote != nil {
		draw = *remote
		layer = false
	}
	if overlay != nil {
		layer = *overlay && ps.portal.Load() != nil
	}
	return draw, draw && layer
}

// Return true only when the source itself has to change. A metadata stream
// can switch between local and composited pointers without another grant.
func (ps *peerSession) updateCursorMode(remote, overlay bool) bool {
	if remote == ps.remoteCursor && overlay == ps.cursorOverlay {
		return false
	}
	portal := ps.portal.Load()
	if ps.applied.Pipeline == "" || portal == nil || portal.cursor == nil || remote && (!overlay || portal.cursorFailed.Load()) {
		return true
	}
	ps.remoteCursor, ps.cursorOverlay = remote, overlay
	ps.cursorOverlayRev++
	ps.confirmCursor(&ps.applied, remote)
	ps.cursorAckPending.Store(true)
	return false
}

func (ps *peerSession) confirmCursor(state *capture.State, requested bool) {
	p := ps.portal.Load()
	if p != nil && p.cursor != nil {
		// The capture may have been restarted in place after a hot toggle.
		requested = ps.remoteCursor
	}
	state.CursorOverlay = requested && ps.cursorOverlay && state.Pipeline != "" && !state.CursorIncluded && p != nil && p.cursor != nil && !p.cursorFailed.Load()
	state.CursorUnavailable = requested && state.Pipeline != "" && !state.CursorIncluded && !state.CursorOverlay
}

func (a *Agent) cursorObserverLost(ps *peerSession, p *portalInput) {
	if p.cursorFailed.Swap(true) {
		return
	}
	ps.capLock.Lock()
	if ps.portal.Load() != p || !ps.applied.CursorOverlay {
		ps.capLock.Unlock()
		return
	}
	ps.confirmCursor(&ps.applied, ps.remoteCursor)
	ps.capLock.Unlock()
	a.publishCaptureState(ps, nil)
}

type overlayPositionSync struct {
	source               *portalInput
	revision             uint64
	initialized, visible bool
	point                image.Point
	bounds               image.Rectangle
	last                 time.Time
}

// Movement is replaceable. Preserve visibility edges and always retry the
// latest position after congestion without queuing intermediate coordinates.
func (c *overlayPositionSync) send(ctx context.Context, ps *peerSession, sample hostinput.Observation, locked bool, now time.Time) {
	bounds := sample.Bounds
	point := image.Pt(sample.X, sample.Y)
	visible := !locked && sample.CursorShowing && !sample.Image.Empty && point.In(bounds) && bounds.Dx() > 1 && bounds.Dy() > 1
	if c.initialized && c.visible == visible {
		if !visible || (c.point == point && c.bounds == bounds) || now.Sub(c.last) < 2*hostinput.SampleInterval-time.Millisecond || len(ps.relayCtrlCh) > 4 {
			return
		}
		ps.ctrlLock.Lock()
		dc := ps.ctrlCh
		ps.ctrlLock.Unlock()
		if dc != nil && dc.BufferedAmount() > 4096 {
			return
		}
	}
	var x, y float64
	if visible {
		axis := func(v, size int) float64 {
			return float64((int64(v)*100000+int64(size-1)/2)/int64(size-1)) / 100000
		}
		x = axis(point.X-bounds.Min.X, bounds.Dx())
		y = axis(point.Y-bounds.Min.Y, bounds.Dy())
	}
	pkt, _ := json.Marshal(struct {
		Type    string  `json:"type"`
		Visible bool    `json:"visible"`
		X       float64 `json:"x"`
		Y       float64 `json:"y"`
	}{"cursor.position", visible, x, y})
	// Claim the send while the snapshot is current. Capture-state receipts
	// defer to this send, so a late position cannot overtake a cancellation.
	ps.capLock.Lock()
	ready := ps.portal.Load() == c.source && ps.cursorOverlayRev == c.revision &&
		ps.applied.CursorOverlay && !ps.cursorAckPending.Load() && ps.cursorPositionSend.TryLock()
	ps.capLock.Unlock()
	if !ready {
		return
	}
	defer ps.cursorPositionSend.Unlock()
	if ps.sendControl(ctx, pkt, false, false) {
		c.initialized, c.visible, c.point, c.bounds, c.last = true, visible, point, bounds, now
	}
}
