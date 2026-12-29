package mobilecore

import (
	"bytes"
	"context"
	"encoding/binary"
	"time"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4/pkg/media"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
)

// Android encoders can emit an av1C decoder record instead of raw config
// OBUs. Strip the container header and make the final OBU self-delimiting
// before concatenating it with a frame. Sized access units need no copy.
func normalizeShareAV1(data []byte, config bool) []byte {
	if len(data) > stream.MaxVideoFrameSize {
		return nil
	}
	if config && len(data) >= 4 && data[0] == 0x81 {
		data = data[4:]
	}
	for unit := data; len(unit) != 0; {
		header, body, rest, ok := stream.NextAV1OBU(unit)
		if !ok {
			return nil
		}
		if header[0]&2 == 0 {
			prefix := len(data) - len(unit)
			out := make([]byte, 0, len(data)+binary.MaxVarintLen32)
			out = append(out, data[:prefix+len(header)]...)
			out[prefix] |= 2
			out = binary.AppendUvarint(out, uint64(len(body)))
			return append(out, body...)
		}
		unit = rest
	}
	return data
}

// PushCodecConfig caches decoder parameter sets for newly joined viewers.
func (h *ScreenHost) PushCodecConfig(codec string, cfg []byte) {
	norm := normalizeShareCodec(codec)
	if norm == "av1" {
		cfg = normalizeShareAV1(cfg, true)
	}
	if len(cfg) == 0 {
		return
	}
	cp := make([]byte, len(cfg))
	copy(cp, cfg)
	h.viewersMu.Lock()
	h.activeCode = norm
	h.codecCfg = cp
	h.viewersMu.Unlock()
}

// NeedsVideoFrame skips copying MediaCodec buffers across JNI when all
// viewers are paused or waiting for a keyframe. Always retain codec config.
func (h *ScreenHost) NeedsVideoFrame(isKey bool) bool {
	h.viewersMu.RLock()
	defer h.viewersMu.RUnlock()
	for _, v := range h.viewers {
		if v.paused.Load() == 0 && (isKey || !v.needKey.Load()) {
			return true
		}
	}
	return false
}

// AudioCaptureStopped marks a failed AudioRecord for the lifetime of this
// share. New viewers must not negotiate a track that can never deliver audio.
func (h *ScreenHost) AudioCaptureStopped() { h.audioFailed.Store(true) }

func (h *ScreenHost) audioAvailable() bool { return h.cfg.AudioEnabled && !h.audioFailed.Load() }

// NeedsAudioFrame lets the Android reader drain its reusable capture buffer
// without creating a JNI copy, a Go queue entry or an Opus packet.
func (h *ScreenHost) NeedsAudioFrame() bool {
	if !h.audioAvailable() {
		return false
	}
	h.viewersMu.RLock()
	defer h.viewersMu.RUnlock()
	for _, v := range h.viewers {
		if v.wantsAudio() {
			return true
		}
	}
	return false
}

// PushEncodedFrame broadcasts Annex B H.264/H.265 or low-overhead AV1.
func (h *ScreenHost) PushEncodedFrame(codec string, annexB []byte, isKey bool) {
	norm := normalizeShareCodec(codec)
	if norm == "av1" {
		annexB = normalizeShareAV1(annexB, false)
	}
	if len(annexB) == 0 || len(annexB) > stream.MaxVideoFrameSize {
		return
	}
	h.viewersMu.RLock()
	if len(h.viewers) == 0 {
		h.viewersMu.RUnlock()
		return
	}
	payload := annexB
	owned := false
	if isKey && len(h.codecCfg) > 0 && h.activeCode == norm && (norm != "av1" || !stream.AV1DecoderReady(payload)) {
		// A temporal delimiter, if present, must stay first.
		prefix := 0
		if norm == "av1" && annexB[0]>>3 == 2 {
			_, _, rest, _ := stream.NextAV1OBU(annexB)
			prefix = len(annexB) - len(rest)
		}
		owned = true
		payload = make([]byte, 0, len(h.codecCfg)+len(annexB))
		payload = append(payload, annexB[:prefix]...)
		payload = append(payload, h.codecCfg...)
		payload = append(payload, annexB[prefix:]...)
	}
	var local [4]*shareViewer
	list := local[:0]
	for _, v := range h.viewers {
		if v.paused.Load() == 0 {
			list = append(list, v)
		}
	}
	h.viewersMu.RUnlock()

	if len(payload) > stream.MaxVideoFrameSize {
		return
	}
	if norm == "av1" {
		isKey = stream.AV1DecoderReady(payload)
	}

	dur := time.Second / time.Duration(max(1, h.cfg.FPS))
	var flag byte
	if isKey {
		flag |= stream.RelayFlagKeyframe
	}
	qCodec := qstream.CodecH264
	if norm == "h265" {
		flag |= stream.RelayFlagHEVC
		qCodec = qstream.CodecH265
	} else if norm == "av1" {
		flag |= stream.RelayFlagAV1
		qCodec = qstream.CodecAV1
	}

	// gomobile owns annexB only for this call. All direct senders can
	// share one immutable copy, including an already assembled keyframe.
	frame := shareVideoFrame{codec: byte(qCodec), key: isKey, period: dur}
	request := false
	for _, v := range list {
		if v.paused.Load() != 0 || (v.needKey.Load() && !isKey) {
			continue
		}
		if v.directVideo != nil {
			if frame.data == nil {
				if owned {
					frame.data = payload
				} else {
					frame.data = bytes.Clone(payload)
				}
			}
			if queueShareVideo(v, v.directVideo, frame, isKey) {
				request = true
			}
		} else if v.relayVideo != nil {
			pkt := make([]byte, stream.RelayVideoHeader+len(payload))
			pkt[0] = stream.RelayVideo
			pkt[1] = flag
			elapsedMs := uint32(time.Since(v.startTime).Milliseconds())
			binary.BigEndian.PutUint32(pkt[2:6], elapsedMs)
			copy(pkt[stream.RelayVideoHeader:], payload)
			if queueShareVideo(v, v.relayVideo, pkt, isKey) {
				request = true
			}
		}
	}
	if request {
		h.requestKeyframe()
	}
}

type shareVideoFrame struct {
	data   []byte
	codec  byte
	key    bool
	period time.Duration
}

// A blocked QUIC write can take 250 ms. Never hold up MediaCodec, audio
// or other viewers. Missing a delta invalidates only this viewer's chain.
func queueShareVideo[T any](v *shareViewer, queue chan T, frame T, key bool) bool {
	v.mediaMu.Lock()
	defer v.mediaMu.Unlock()
	if v.paused.Load() != 0 || (v.needKey.Load() && !key) {
		return false
	}
	if key {
		if len(queue) == cap(queue) {
			// A fresh random-access point supersedes a full backlog.
			discardShareQueue(queue)
		}
		v.needKey.Store(false)
	}
	select {
	case queue <- frame:
		return false
	default:
		v.needKey.Store(true)
		discardShareQueue(queue)
		return true
	}
}

func (v *shareViewer) writeDirectVideo(f shareVideoFrame) error {
	if v.quicConn != nil {
		return v.quicConn.WriteTrackedVideo(f.data, f.codec, f.key, f.period, nil)
	}
	return v.track.WriteSample(media.Sample{Data: f.data, Duration: f.period})
}

func (h *ScreenHost) sendDirectVideo(ctx context.Context, v *shareViewer, write func(shareVideoFrame) error) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case frame := <-v.directVideo:
			if v.paused.Load() != 0 || (v.needKey.Load() && !frame.key) || ctx.Err() != nil {
				continue
			}
			if err := write(frame); err != nil && ctx.Err() == nil {
				v.mediaMu.Lock()
				discardShareQueue(v.directVideo)
				request := !v.needKey.Swap(true) && v.paused.Load() == 0
				v.mediaMu.Unlock()
				if request {
					h.requestKeyframe()
				}
			}
		}
	}
}

// PushAudioPCM queues 48kHz stereo PCM16 LE from AudioRecord. Encoding and
// network sends happen on a separate goroutine so capture can keep reading.
func (h *ScreenHost) PushAudioPCM(pcm16LE []byte) {
	if h.audioPCM == nil || len(pcm16LE) == 0 {
		return
	}
	queueShareAudio(h.audioPCM, append([]byte(nil), pcm16LE...))
}

func queueShareAudio(queue chan []byte, frame []byte) {
	select {
	case queue <- frame:
		return
	default:
	}
	// Live audio is more useful than building latency during congestion.
	select {
	case <-queue:
	default:
	}
	select {
	case queue <- frame:
	default:
	}
}

func (h *ScreenHost) runAudio(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case pcm := <-h.audioPCM:
			h.broadcastAudio(pcm)
		}
	}
}

func (h *ScreenHost) broadcastAudio(pcm16LE []byte) {
	h.viewersMu.RLock()
	var local [4]*shareViewer
	list := local[:0]
	for _, v := range h.viewers {
		if v.wantsAudio() {
			list = append(list, v)
		}
	}
	h.viewersMu.RUnlock()
	if len(list) == 0 {
		h.opusUsed = 0
		return
	}

	if h.opusEnc == nil {
		enc, err := opus.NewEncoder(
			opus.WithSampleRate(48000),
			opus.WithChannels(2),
			opus.WithBitrate(96000),
			opus.WithVBR(true),
		)
		if err != nil {
			return
		}
		h.opusEnc = enc
	}

	data := pcm16LE
	for len(data) > 0 {
		n := copy(h.opusPCM[h.opusUsed:], data)
		h.opusUsed += n
		data = data[n:]
		if h.opusUsed < len(h.opusPCM) {
			continue
		}
		h.opusUsed = 0
		// The relay needs one leading tag byte. All writers consume these
		// bytes read-only, so they can share one packet across transports.
		pkt := make([]byte, 1+1275)
		pkt[0] = stream.RelayAudio
		size, err := h.opusEnc.Encode(h.opusPCM[:], pkt[1:])
		if err != nil || size <= 0 {
			continue
		}
		pkt = pkt[:size+1]
		for _, v := range list {
			v.mediaMu.Lock()
			if v.wantsAudio() {
				if v.directAudio != nil {
					queueShareAudio(v.directAudio, pkt[1:])
				} else if v.relayAudio != nil {
					queueShareAudio(v.relayAudio, pkt)
				}
			}
			v.mediaMu.Unlock()
		}
	}
}

func (v *shareViewer) wantsAudio() bool {
	return v.paused.Load() == 0 && !v.muted.Load() && (v.directAudio != nil || v.relayAudio != nil)
}

func (v *shareViewer) writeWebRTCAudio(packet []byte) error {
	return v.audioTrack.WriteSample(media.Sample{Data: packet, Duration: 20 * time.Millisecond})
}

func (v *shareViewer) sendDirectAudio(ctx context.Context, write func([]byte) error) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case packet := <-v.directAudio:
			if v.wantsAudio() {
				_ = write(packet)
			}
		}
	}
}
