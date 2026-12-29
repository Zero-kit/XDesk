package fileclipboard

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/stream"
)

const (
	EnableType = "clipboard.files.enable"
	ReadyType  = "clipboard.files.ready"
)

// Start mirrors clipboard file metadata only after capability and policy checks
// on both peers. The local clipboard adapter, not the network, initiates pulls.
func Start(ctx context.Context, send func(context.Context, []byte) bool, progress func(int64, int64)) *stream.ClipboardLink {
	var link *stream.ClipboardLink
	var generation atomic.Uint64
	link = stream.NewClipboardLink(ctx, send, func(offer stream.ClipboardFileOffer) {
		current := generation.Add(1)
		active := func() bool {
			select {
			case <-link.Done():
				return false
			default:
				return generation.Load() == current
			}
		}
		if !active() || len(offer.Files) == 0 {
			invalidateInactiveOffer()
			return
		}
		names := make([]string, 0, len(offer.Files))
		for _, file := range offer.Files {
			names = append(names, file.Name)
		}
		Offer(names, active, func() ([]string, error) {
			paste, cancel := context.WithTimeout(ctx, 3*time.Minute)
			defer cancel()
			return link.Pull(paste, offer.ID)
		})
	}, progress)
	go func() {
		// Reconnecting should not publish a clipboard that predates the connection.
		last := Sequence()
		previous, _ := ReadFiles()
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		defer invalidateInactiveOffer()
		for {
			select {
			case <-link.Done():
				return
			case <-ticker.C:
				current := Sequence()
				if current != 0 && current == last {
					continue
				}
				files, ok := ReadFiles()
				if !ok {
					continue
				}
				if (current == last || current == 0) && slices.Equal(previous, files) {
					continue
				}
				last, previous = current, files
				link.Publish(files)
			}
		}
	}()
	return link
}

// latestOffer retains one pending publication while the native clipboard
// thread is busy fulfilling a paste. Publishers keep only the newest offer.
type latestOffer[T any] struct {
	mu    sync.Mutex
	ready chan T
}

func (slot *latestOffer[T]) post(active func() bool, value T) {
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if !active() {
		return
	}
	select {
	case <-slot.ready:
	default:
	}
	slot.ready <- value
}
