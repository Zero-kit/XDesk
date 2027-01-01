// Package decoder buffers encoded video across route, codec and range changes.
package decoder

import (
	"bytes"
	"sync"
	"time"

	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
)

// Frame retains its route identity so late presentation can be discarded.
type Frame[Owner comparable] struct {
	Data     []byte
	Codec    string
	HDR10    bool
	Owner    Owner
	QueuedAt time.Time
}

// Ready requires the configuration and random access data needed to start
// a fresh decoder. Keyframe may also reuse an existing decoder's configuration.
func Ready(data []byte, codec string) bool {
	if codec == "AV1" {
		return stream.AV1DecoderReady(data)
	}
	return stream.DecoderAccessUnitReady(data, codec == "H.265")
}

func Keyframe(data []byte, codec string) bool {
	if codec == "AV1" {
		return stream.AV1DecoderReady(data)
	}
	return qstream.ContainsIDR(data, codec == "H.265")
}

type Queue[Owner comparable] struct {
	mu             sync.Mutex
	frames         chan Frame[Owner]
	owner          Owner
	codec          string
	hdr10, waitKey bool
	// Only the Windows burst buffer tracks compressed sizes. The last
	// len(frames) entries always correspond to the remaining FIFO suffix.
	sizes     []int
	immediate bool
}

func New[Owner comparable](depth int) Queue[Owner] {
	return Queue[Owner]{frames: make(chan Frame[Owner], max(1, depth))}
}

// NewWindows allows a short burst during decoder startup or Wi-Fi jitter.
// Never delay a ready frame to fill this buffer. The renderer drains it
// independently of DXGI refresh and coalesces only decoded pictures.
func NewWindows[Owner comparable]() Queue[Owner] {
	const depth = 12
	return Queue[Owner]{
		frames: make(chan Frame[Owner], depth),
		sizes:  make([]int, 0, depth),
	}
}

// SetWindowsPacing keeps the original three-frame limit if Present can block
// decoding. Let any intact prefix drain rather than dropping dependencies.
func (q *Queue[Owner]) SetWindowsPacing(paced bool) {
	q.mu.Lock()
	q.immediate = !paced
	q.mu.Unlock()
}

// Push is serialized. Consumers can only shorten the queue between this
// snapshot and the send, so races can overestimate but never undercount.
func (q *Queue[Owner]) full(size int) bool {
	n := len(q.frames)
	if n == cap(q.frames) || (q.immediate && n >= 3) {
		return true
	}
	if q.sizes == nil {
		return false
	}
	copy(q.sizes, q.sizes[len(q.sizes)-n:])
	q.sizes = q.sizes[:n]
	for _, v := range q.sizes {
		size += v
	}
	return size > stream.MaxVideoFrameSize
}

func (q *Queue[Owner]) Frames() <-chan Frame[Owner] { return q.frames }

func (q *Queue[Owner]) WaitingForKey() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.waitKey
}

// Push owns a copy of the payload. Drops are attributed only to the current
// route and format. A missing reference requests a new random access frame.
func (q *Queue[Owner]) Push(owner Owner, data []byte, codec string, hdr10 bool) (dropped int64, refresh bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	hdr10 = hdr10 && codec == "H.265"
	// A codec or range change can reset the transform on the same route.
	// Reserve the queue for the new decoder's keyframe and deltas.
	switched := q.codec != "" && (q.owner != owner || q.codec != codec || q.hdr10 != hdr10)
	q.owner, q.codec, q.hdr10 = owner, codec, hdr10
	// Even a replacement IDR must fit on its own before discarding the prefix.
	if q.sizes != nil && len(data) > stream.MaxVideoFrameSize {
		q.waitKey = true
		return 1, true
	}
	if switched || q.waitKey || q.full(len(data)) {
		// Keep the intact prefix (it may contain our only IDR). Once a delta
		// is missing, the following deltas cannot be decoded or usefully queued.
		if !Keyframe(data, codec) {
			q.waitKey = true
			return 1, true
		}
		// A new keyframe supersedes the old backlog.
	drain:
		for {
			select {
			case old := <-q.frames:
				if old.Owner == owner && old.Codec == codec && old.HDR10 == hdr10 {
					dropped++
				}
			default:
				break drain
			}
		}
		q.waitKey = false
		q.sizes = q.sizes[:0]
	}
	if q.sizes != nil {
		q.sizes = append(q.sizes, len(data))
	}
	q.frames <- Frame[Owner]{Data: bytes.Clone(data), Codec: codec, HDR10: hdr10, Owner: owner, QueuedAt: time.Now()}
	return dropped, false
}
