package hostagent

import (
	"context"
	"encoding/binary"
	"sync/atomic"
	"time"

	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"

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

func setActiveVideo(w CodecAwareSampleWriter, hevc, hdr10 bool) {
	if wire, ok := w.(interface{ setVideoFormat(string, bool) }); ok {
		wire.setVideoFormat(annexBCodec(hevc), hdr10)
	} else {
		w.SetActiveCodec(hevc)
	}
}

func annexBCodec(hevc bool) string {
	if hevc {
		return codecHEVC
	}
	return codecH264
}

// Publish codec and transfer function in one operation. A fallback to SDR
// (including Main 8-bit HEVC) must always clear the HDR10 flag.
type wireVideoCodec struct{ flags atomic.Uint32 }

func (w *wireVideoCodec) SetActiveCodec(v bool)           { w.SetActiveCodecName(annexBCodec(v)) }
func (w *wireVideoCodec) SetActiveCodecName(codec string) { w.setVideoFormat(codec, false) }
func (w *wireVideoCodec) setVideoFormat(codec string, hdr10 bool) {
	var flags byte
	switch codec {
	case codecAV1:
		flags = stream.RelayFlagAV1
	case codecHEVC:
		flags = stream.RelayFlagHEVC
		if hdr10 {
			flags |= stream.RelayFlagHDR10
		}
	}
	w.flags.Store(uint32(flags))
}
func (w *wireVideoCodec) quicCodec() byte {
	flags := byte(w.flags.Load())
	if flags&stream.RelayFlagAV1 != 0 {
		return qstream.CodecAV1
	}
	if flags&stream.RelayFlagHEVC == 0 {
		return qstream.CodecH264
	}
	if flags&stream.RelayFlagHDR10 != 0 {
		return qstream.CodecH265 | qstream.CodecFlagHDR10
	}
	return qstream.CodecH265
}

type quicSampleWriter struct {
	hc        *qstream.HostConn
	forceH264 atomic.Bool
	wireVideoCodec
}

func (w *quicSampleWriter) PreferHEVC() bool {
	return !w.forceH264.Load()
}

func (w *quicSampleWriter) WriteSample(s media.Sample) error { return w.writeTracked(s, nil) }
func (w *quicSampleWriter) writeTracked(s media.Sample, first *atomic.Bool) error {
	if w.hc == nil || len(s.Data) == 0 {
		return nil
	}
	codec := w.quicCodec()
	if codec == qstream.CodecAV1 {
		return w.hc.WriteTrackedVideo(s.Data, codec, av1DecoderReady(s.Data), s.Duration, first)
	}
	hevc := codec&^qstream.CodecFlagHDR10 == qstream.CodecH265
	// Capture emits a single access unit; inspecting its first slice
	// avoids scanning every byte of every delta frame on direct streams.
	key, _ := stream.AnnexBFrameKind(s.Data, hevc)
	return w.hc.WriteTrackedVideo(s.Data, codec, key, s.Duration, first)
}

type relayFrame struct {
	data  []byte
	first *atomic.Bool
	at    time.Time
}

func (f relayFrame) RelayVideoInfo() ([]byte, time.Time) { return f.data, f.at }

func (f relayFrame) sent(ps *peerSession) {
	msg := f.data
	if len(msg) > stream.RelayVideoHeader && msg[0] == stream.RelayVideo {
		ps.videoBytesSent.Add(uint64(len(msg) - stream.RelayVideoHeader))
		ps.videoSent.Add(1)
		if msg[1]&stream.RelayFlagKeyframe != 0 && (msg[1]&stream.RelayFlagAV1 != 0 || qstream.ContainsIDR(msg[stream.RelayVideoHeader:], msg[1]&stream.RelayFlagHEVC != 0)) {
			ps.keysSent.Add(1)
			if f.first != nil {
				f.first.Store(true)
			}
		}
	}
}

type wsSampleWriter struct {
	keys       *atomic.Uint64
	standby    *atomic.Bool
	refresh    func(stream.RelayRefresh)
	ctx        context.Context
	ch         chan relayFrame
	frameType  byte
	startTime  time.Time
	video      stream.RelayVideoQueue[relayFrame]
	queued     atomic.Int64
	preferHEVC atomic.Bool
	wireVideoCodec
}

func (w *wsSampleWriter) PreferHEVC() bool {
	return w.preferHEVC.Load()
}

func (w *wsSampleWriter) WriteSample(s media.Sample) error { return w.writeTracked(s, nil) }
func (w *wsSampleWriter) writeTracked(s media.Sample, first *atomic.Bool) error {
	if len(s.Data) == 0 || w.ctx.Err() != nil || w.standby != nil && w.standby.Load() {
		return nil
	}
	now := time.Now()
	if w.frameType == stream.RelayAudio {
		pkt := make([]byte, 1+len(s.Data))
		pkt[0] = stream.RelayAudio
		copy(pkt[1:], s.Data)
		frame := relayFrame{data: pkt, at: now}
		// Audio uses a separate short queue. Prefer recent samples after a stall.
		select {
		case w.ch <- frame:
			return nil
		default:
		}
		select {
		case <-w.ch:
		default:
		}
		select {
		case w.ch <- frame:
		default:
		}
		return nil
	}

	flags := byte(w.flags.Load())
	av1, hevc := flags&stream.RelayFlagAV1 != 0, flags&stream.RelayFlagHEVC != 0
	var key bool
	if av1 {
		key = av1DecoderReady(s.Data)
	} else {
		// Inspect the first slice directly, without cloning every NAL unit.
		key, _ = stream.AnnexBFrameKind(s.Data, hevc)
	}
	if key && w.keys != nil {
		w.keys.Add(1)
	}
	size := stream.RelayVideoHeader + len(s.Data)
	if skip, refresh := w.video.Skip(w.ch, &w.queued, size, key, now); skip {
		if refresh != stream.RelayOK && w.refresh != nil {
			w.refresh(refresh)
		}
		return nil
	}
	pkt := make([]byte, size)
	pkt[0] = stream.RelayVideo
	if key {
		pkt[1] |= stream.RelayFlagKeyframe
	}
	pkt[1] |= flags
	binary.BigEndian.PutUint32(pkt[2:6], uint32(now.Sub(w.startTime).Milliseconds()))
	copy(pkt[stream.RelayVideoHeader:], s.Data)
	frame := relayFrame{data: pkt, first: first, at: now}
	if refresh := w.video.Push(w.ch, &w.queued, frame, key); refresh != stream.RelayOK && w.refresh != nil {
		w.refresh(refresh)
	}
	return nil
}

func (w *wsSampleWriter) takeVideo(frame relayFrame, now time.Time) bool {
	send, refresh := w.video.Take(w.ch, &w.queued, frame, now)
	if refresh != stream.RelayOK && w.refresh != nil {
		w.refresh(refresh)
	}
	return send
}
