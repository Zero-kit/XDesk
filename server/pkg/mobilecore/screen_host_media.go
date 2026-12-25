package mobilecore

import (
	"context"
	"encoding/binary"
	"time"

	"github.com/pion/opus"
	"github.com/pion/webrtc/v4/pkg/media"
	"xdesk/server/internal/qstream"
)

// PushCodecConfig caches Annex-B SPS/PPS/VPS parameter sets for newly joined viewers.
func (h *ScreenHost) PushCodecConfig(codec string, cfg []byte) {
	if len(cfg) == 0 {
		return
	}
	cp := make([]byte, len(cfg))
	copy(cp, cfg)
	h.viewersMu.Lock()
	h.activeCode = normalizeShareCodec(codec)
	h.codecCfg = cp
	h.viewersMu.Unlock()
}

// PushEncodedFrame broadcasts an encoded Annex-B H.264 / H.265 / AV1 frame to all active viewers.
func (h *ScreenHost) PushEncodedFrame(codec string, annexB []byte, isKey bool) {
	if len(annexB) == 0 {
		return
	}
	norm := normalizeShareCodec(codec)
	h.viewersMu.RLock()
	if len(h.viewers) == 0 {
		h.viewersMu.RUnlock()
		return
	}
	payload := annexB
	if isKey && len(h.codecCfg) > 0 {
		buf := make([]byte, len(h.codecCfg)+len(annexB))
		copy(buf, h.codecCfg)
		copy(buf[len(h.codecCfg):], annexB)
		payload = buf
	}
	list := make([]*shareViewer, 0, len(h.viewers))
	for _, v := range h.viewers {
		list = append(list, v)
	}
	h.viewersMu.RUnlock()

	dur := time.Second / time.Duration(max(1, h.cfg.FPS))
	var flag byte
	if isKey {
		flag |= 0x01
	}
	qCodec := qstream.CodecH264
	if norm == "h265" {
		flag |= 0x02
		qCodec = qstream.CodecH265
	} else if norm == "av1" {
		flag |= 0x04
		qCodec = qstream.CodecAV1
	}

	for _, v := range list {
		if v.needKey.Load() && !isKey {
			continue
		}
		if isKey {
			v.needKey.Store(false)
		}
		if v.quicConn != nil {
			_ = v.quicConn.WriteVideoFrameCodec(payload, byte(qCodec), isKey)
		} else if v.track != nil {
			_ = v.track.WriteSample(media.Sample{Data: payload, Duration: dur})
		} else if v.relayVideo != nil {
			pkt := make([]byte, 6+len(payload))
			pkt[0] = 0x01
			pkt[1] = flag
			elapsedMs := uint32(time.Since(v.startTime).Milliseconds())
			binary.BigEndian.PutUint32(pkt[2:6], elapsedMs)
			copy(pkt[6:], payload)
			select {
			case v.relayVideo <- pkt:
			default:
				if isKey {
					select {
					case <-v.relayVideo:
					default:
					}
					select {
					case v.relayVideo <- pkt:
					default:
					}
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
	hasViewers := len(h.viewers) > 0
	var list []*shareViewer
	if hasViewers {
		list = make([]*shareViewer, 0, len(h.viewers))
		for _, v := range h.viewers {
			list = append(list, v)
		}
	}
	h.viewersMu.RUnlock()
	if !hasViewers {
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
		pkt := make([]byte, 1275)
		size, err := h.opusEnc.Encode(h.opusPCM[:], pkt)
		if err != nil || size <= 0 {
			continue
		}
		opusData := pkt[:size]
		for _, v := range list {
			if v.directAudio != nil {
				queueShareAudio(v.directAudio, opusData)
			} else if v.relayAudio != nil {
				buf := make([]byte, 1+len(opusData))
				buf[0] = 0x02
				copy(buf[1:], opusData)
				queueShareAudio(v.relayAudio, buf)
			}
		}
	}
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
			_ = write(packet)
		}
	}
}
