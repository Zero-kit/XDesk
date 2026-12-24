package hostagent

import (
	"context"
	"encoding/binary"
	"sync/atomic"
	"time"

	"xdesk/server/internal/qstream"

	"github.com/pion/webrtc/v4/pkg/media"
)

func markAudioError(track SampleWriter, failed bool) {
	if w, ok := track.(sessionAudioWriter); ok {
		w.ps.audioFailed.Store(failed)
	}
}

type sessionAudioWriter struct{ ps *peerSession }

func (w sessionAudioWriter) WriteSample(s media.Sample) error {
	if w.ps.standby.Load() || w.ps.audioMuted.Load() || w.ps.audioTrack == nil {
		return nil
	}
	w.ps.audioFailed.Store(false)
	return w.ps.audioTrack.WriteSample(s)
}

type quicAudioWriter struct{ hc *qstream.HostConn }

func (w quicAudioWriter) WriteSample(s media.Sample) error { return w.hc.WriteAudio(s.Data) }

type quicSampleWriter struct {
	hc        *qstream.HostConn
	forceH264 atomic.Bool
	isHEVC    atomic.Bool
	isAV1     atomic.Bool
}

func (w *quicSampleWriter) PreferHEVC() bool {
	return !w.forceH264.Load()
}

func (w *quicSampleWriter) SetActiveCodec(v bool) {
	w.isHEVC.Store(v)
	w.isAV1.Store(false)
}

func (w *quicSampleWriter) SetActiveCodecName(codec string) {
	switch codec {
	case codecAV1:
		w.isAV1.Store(true)
		w.isHEVC.Store(false)
	case codecHEVC:
		w.isHEVC.Store(true)
		w.isAV1.Store(false)
	default:
		w.isHEVC.Store(false)
		w.isAV1.Store(false)
	}
}

func (w *quicSampleWriter) WriteSample(s media.Sample) error { return w.writeTracked(s, nil) }
func (w *quicSampleWriter) writeTracked(s media.Sample, first *atomic.Bool) error {
	if w.hc == nil || len(s.Data) == 0 {
		return nil
	}
	if w.isAV1.Load() {
		return w.hc.WriteTrackedVideo(s.Data, qstream.CodecAV1, IsAV1Keyframe(s.Data), first)
	}
	hevc := w.isHEVC.Load()
	codec := byte(qstream.CodecH264)
	if hevc {
		codec = qstream.CodecH265
	}
	return w.hc.WriteTrackedVideo(s.Data, codec, qstream.ContainsIDR(s.Data, hevc), first)
}

type relayFrame struct {
	data  []byte
	first *atomic.Bool
}

func (f relayFrame) sent(ps *peerSession) {
	msg := f.data
	if len(msg) > 6 && msg[0] == 1 {
		ps.videoSent.Add(1)
		if msg[1]&1 != 0 && (msg[1]&4 != 0 || qstream.ContainsIDR(msg[6:], msg[1]&2 != 0)) {
			ps.keysSent.Add(1)
			if f.first != nil {
				f.first.Store(true)
			}
		}
	}
}

type wsSampleWriter struct {
	keys         *atomic.Uint64
	standby      *atomic.Bool
	refresh      func()
	ctx          context.Context
	ch           chan relayFrame
	frameType    byte
	startTime    time.Time
	droppedDelta atomic.Bool
	preferHEVC   atomic.Bool
	isHEVC       atomic.Bool
	isAV1        atomic.Bool
}

func (w *wsSampleWriter) PreferHEVC() bool {
	return w.preferHEVC.Load()
}

func (w *wsSampleWriter) SetActiveCodec(v bool) {
	w.isHEVC.Store(v)
	w.isAV1.Store(false)
}

func (w *wsSampleWriter) SetActiveCodecName(codec string) {
	switch codec {
	case codecAV1:
		w.isAV1.Store(true)
		w.isHEVC.Store(false)
	case codecHEVC:
		w.isHEVC.Store(true)
		w.isAV1.Store(false)
	default:
		w.isHEVC.Store(false)
		w.isAV1.Store(false)
	}
}

func (w *wsSampleWriter) WriteSample(s media.Sample) error { return w.writeTracked(s, nil) }
func (w *wsSampleWriter) writeTracked(s media.Sample, first *atomic.Bool) error {
	if len(s.Data) == 0 || w.ctx.Err() != nil || w.standby != nil && w.standby.Load() {
		return nil
	}
	var pkt []byte
	isKey := false
	if w.frameType == 0x01 {
		av1 := w.isAV1.Load()
		hevc := w.isHEVC.Load()
		if av1 {
			isKey = IsAV1Keyframe(s.Data)
		} else {
			for _, nalu := range SplitAnnexB(s.Data) {
				if len(nalu) > 0 {
					if hevc {
						nt := (nalu[0] >> 1) & 0x3F
						if nt == 19 || nt == 20 || nt == 21 || nt == 32 {
							isKey = true
							break
						}
					} else {
						nt := nalu[0] & 0x1F
						if nt == 5 || nt == 7 {
							isKey = true
							break
						}
					}
				}
			}
		}
		if isKey && w.keys != nil && (av1 || qstream.ContainsIDR(s.Data, hevc)) {
			w.keys.Add(1)
		}
		if !isKey && w.droppedDelta.Load() {
			return nil
		}
		pkt = make([]byte, 6+len(s.Data))
		pkt[0] = 0x01
		if isKey {
			pkt[1] |= 0x01
		}
		if av1 {
			pkt[1] |= 0x04
		} else if hevc {
			pkt[1] |= 0x02
		}
		elapsedMs := uint32(time.Since(w.startTime).Milliseconds())
		binary.BigEndian.PutUint32(pkt[2:6], elapsedMs)
		copy(pkt[6:], s.Data)
	} else {
		pkt = make([]byte, 1+len(s.Data))
		pkt[0] = 0x02
		copy(pkt[1:], s.Data)
	}

	select {
	case <-w.ctx.Done():
		return nil
	case w.ch <- relayFrame{pkt, first}:
		if isKey {
			w.droppedDelta.Store(false)
		}
	default:
		if w.frameType == 0x01 && isKey {
			// Evict one stale frame to let the keyframe through promptly.
			select {
			case <-w.ch:
			default:
			}
			select {
			case <-w.ctx.Done():
			case w.ch <- relayFrame{pkt, first}:
				w.droppedDelta.Store(false)
			default:
			}
		} else if w.frameType == 0x01 {
			w.droppedDelta.Store(true)
			if w.refresh != nil {
				w.refresh()
			}
		}
	}
	return nil
}
