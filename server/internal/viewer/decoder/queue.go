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
}

func New[Owner comparable](depth int) Queue[Owner] {
	return Queue[Owner]{frames: make(chan Frame[Owner], max(1, depth))}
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
	if switched || q.waitKey || len(q.frames) == cap(q.frames) {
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
	}
	q.frames <- Frame[Owner]{Data: bytes.Clone(data), Codec: codec, HDR10: hdr10, Owner: owner, QueuedAt: time.Now()}
	return dropped, false
}
