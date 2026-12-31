package mobilecore

import (
	"bytes"
	"sync/atomic"

	"xdesk/server/internal/stream"
	"xdesk/server/internal/viewer"
)

// The decoder can outlive a transport, a format change, or even a session.
// IDs must never be reused, including when a failed probe returns to WS.
var nextVideoID atomic.Int64

// Frame kinds cross JNI alongside the payload. Keep the values stable for
// the Android decoder queue, where configuration alone must not end recovery.
const (
	videoDelta int32 = iota
	videoConfig
	videoKey
)

func videoFrameKind(data []byte, codec string) int32 {
	if codec == "AV1" {
		if stream.AV1DecoderReady(data) {
			return videoKey
		}
		return videoDelta
	}
	key, headers := stream.AnnexBFrameKind(data, codec == "H.265")
	if key {
		return videoKey
	}
	if headers {
		return videoConfig
	}
	return videoDelta
}

type videoRoute struct {
	id     int64
	owner  viewer.VideoOwner
	codec  string
	hdr10  bool
	avc444 bool
	failed bool
}

// Track actual AVC chroma across split SPS/PPS/keyframes. Avoid scanning
// the picture payload on every delta frame or trusting a requested profile.
func avcChroma444(data []byte, previous bool) bool {
	for {
		i := bytes.Index(data, []byte{0, 0, 1})
		if i < 0 || i+3 >= len(data) {
			return previous
		}
		switch data[i+3] & 31 {
		case 7:
			return stream.Chroma444SPS(data[i:], "h264")
		case 1, 2, 3, 4, 5:
			return previous
		}
		data = data[i+4:]
	}
}

// Called under the viewer handover frame lock, before the JNI callback.
func (s *Session) videoFrame(data []byte, codec string, hdr10 bool) videoRoute {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session == nil {
		return videoRoute{}
	}
	owner := s.session.VideoOwner()
	if owner == (viewer.VideoOwner{}) {
		return videoRoute{}
	}
	previous := s.video
	avc444 := codec == "H.264" && avcChroma444(data, previous.owner == owner && previous.avc444)
	if previous.owner != owner || previous.codec != codec || previous.hdr10 != hdr10 || previous.avc444 != avc444 {
		s.video = videoRoute{
			id: nextVideoID.Add(1), owner: owner, codec: codec, hdr10: hdr10, avc444: avc444,
		}
	}
	return s.video
}

// VideoPresented acknowledges only the route that actually produced output.
func (s *Session) VideoPresented(routeID, dropped int64, lateAV1 bool) {
	s.mu.Lock()
	vs, route := s.session, s.video
	s.mu.Unlock()
	if vs == nil || routeID == 0 || route.id != routeID || route.failed {
		return
	}
	if dropped > 0 || lateAV1 && route.codec == "AV1" {
		vs.VideoDecodeFeedback(route.owner, dropped, lateAV1 && route.codec == "AV1")
	}
	vs.VideoPresentedFor(route.owner)
}

// VideoDecoderFailed asks for a compatible format once per decoder. Plain
// AVC 4:2:0 has no lower mode, so keep trying keyframe recovery in that case.
func (s *Session) VideoDecoderFailed(routeID int64) bool {
	s.mu.Lock()
	vs, route := s.session, s.video
	if vs == nil || routeID == 0 || route.id != routeID || route.failed {
		s.mu.Unlock()
		return true
	}
	if route.codec == "H.264" && !route.avc444 {
		s.mu.Unlock()
		return false
	}
	s.video.failed = true
	s.mu.Unlock()
	vs.VideoDecoderFailedFor(route.owner, route.hdr10, route.avc444)
	return true
}
