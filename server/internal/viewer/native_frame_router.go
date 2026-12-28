package viewer

// nativeFrameRouter is guarded by the platform UI lock. Recovery can reuse an
// attempt with a new video epoch, so an attempt alone cannot identify output.
type nativeFrameRouter struct {
	id    uint64
	codec string
	hdr10 bool
	VideoOwner
}

func (r *nativeFrameRouter) activate(session *Session, codec string, hdr10 bool) uint64 {
	if session == nil {
		return 0
	}
	owner := session.VideoOwner()
	if owner.source == nil {
		return 0
	}
	if r.VideoOwner != owner || r.codec != codec || r.hdr10 != hdr10 {
		*r = nativeFrameRouter{id: r.id + 1, codec: codec, hdr10: hdr10, VideoOwner: owner}
	}
	return r.id
}

func (r nativeFrameRouter) owns(session *Session, id uint64) bool {
	return session != nil && id != 0 && r.id == id && session.ownsVideo(r.VideoOwner)
}
