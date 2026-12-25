package hostagent

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"log"
	"net/http"
	"net/url"
	"time"

	"xdesk/server/internal/stream"
)

// encodeScaledJPEG downscales src to at most maxWidth pixels wide (preserving aspect ratio)
// using fast sampling and encodes it as a compact JPEG thumbnail.
func encodeScaledJPEG(src image.Image, maxWidth int, quality int) ([]byte, error) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return nil, nil
	}
	if maxWidth <= 0 {
		maxWidth = 480
	}
	if quality <= 0 || quality > 95 {
		quality = 65
	}

	var out image.Image = src
	if sw > maxWidth {
		dw := maxWidth
		dh := max(1, (sh*dw)/sw)
		dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
		for y := 0; y < dh; y++ {
			sy := b.Min.Y + (y*sh)/dh
			rowOff := y * dst.Stride
			for x := 0; x < dw; x++ {
				sx := b.Min.X + (x*sw)/dw
				r, g, bl, _ := src.At(sx, sy).RGBA()
				off := rowOff + x*4
				dst.Pix[off] = uint8(r >> 8)
				dst.Pix[off+1] = uint8(g >> 8)
				dst.Pix[off+2] = uint8(bl >> 8)
				dst.Pix[off+3] = 255
			}
		}
		out = dst
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (a *Agent) handlePreviewRequest(parent context.Context) {
	a.capturePreviewRequest(parent, CapturePreviewJPEG)
}

func (a *Agent) capturePreviewRequest(parent context.Context, capture func(int) ([]byte, error)) {
	if a.privacyActive.Load() {
		return
	}
	if !a.previewBusy.CompareAndSwap(false, true) {
		return
	}
	defer a.previewBusy.Store(false)

	a.previewMu.Lock()
	if a.privacyActive.Load() {
		a.previewMu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	a.previewCancel = cancel
	a.previewMu.Unlock()
	defer func() {
		cancel()
		a.previewMu.Lock()
		a.previewCancel = nil
		a.previewMu.Unlock()
	}()
	jpg, err := capture(480)
	if err != nil {
		log.Printf("[preview] capture failed: %v", err)
		return
	}
	if len(jpg) == 0 || ctx.Err() != nil {
		return
	}
	endpoint := a.cfg.ServerURL + "/api/devices/" + url.PathEscape(a.cfg.DeviceID) + "/preview"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(jpg))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", "image/jpeg")
	resp, err := stream.APIClient.Do(req)
	if err != nil {
		log.Printf("[preview] upload failed: %v", err)
		return
	}
	if resp != nil {
		if resp.StatusCode >= 300 {
			log.Printf("[preview] upload http %d", resp.StatusCode)
		}
		_ = resp.Body.Close()
	}
}
