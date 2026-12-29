package hostagent

import (
	"fmt"
	"strings"

	"xdesk/server/internal/hostagent/encode"
	"xdesk/server/internal/stream"

	"github.com/pion/webrtc/v4"
)

func supportsHotBitrate(pipeline string) bool {
	return strings.HasPrefix(pipeline, "ScreenCaptureKit + VideoToolbox") ||
		strings.HasPrefix(pipeline, "DXGI + D3D11 + Hardware MFT")
}

func supportsAdaptiveBitrate(pipeline string) bool {
	return supportsHotBitrate(pipeline) || encode.SupportsCLIBitrate(pipeline) ||
		strings.HasPrefix(pipeline, "Wayland + PipeWire DMA-BUF + xdesk_media (") ||
		strings.HasPrefix(pipeline, "X11 + xdesk_media (") || strings.HasPrefix(pipeline, "DXGI + D3D11 + xdesk_media (")
}

func sendLatestBitrate(ch chan int, kbps int) {
	if ch == nil || kbps <= 0 {
		return
	}
	select {
	case ch <- kbps:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- kbps:
		default:
		}
	}
}

func (a *Agent) pushHotBitrate(ps *peerSession, kbps int) {
	ps.capLock.Lock()
	// A route or preference change may have superseded this feedback.
	if ps.abr != nil && kbps != ps.abr.Current() {
		ps.capLock.Unlock()
		return
	}
	if ps.bitrateCh == nil || ps.applied.FPS <= 0 || !supportsAdaptiveBitrate(ps.applied.Pipeline) {
		ps.capLock.Unlock()
		return
	}
	// Let the active encoder consume the target. Native pipelines adjust
	// in place. The C11 media library replaces the encoder on its existing
	// frame pool. CLI pipelines debounce and reuse the same source and codec.
	ps.applied.Bitrate = kbps
	sendLatestBitrate(ps.bitrateCh, kbps)
	ps.capLock.Unlock()
	a.publishCaptureState(ps, nil)
}

// The viewer may request a direct preset before ICE selects a relay.
func (ps *peerSession) routeBitrate(quality string) int {
	if cap := stream.RelayBitrateCap(quality); ps.usingTURN && cap > 0 {
		return min(ps.requestedKbps, cap)
	}
	return ps.requestedKbps
}

func (a *Agent) selectedPairChanged(ps *peerSession, pair *webrtc.ICECandidatePair) {
	if pair == nil || pair.Local == nil || pair.Remote == nil {
		return
	}
	relay := pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote.Typ == webrtc.ICECandidateTypeRelay
	ps.capLock.Lock()
	if ps.abr != nil {
		ps.abr.SelectPath(fmt.Sprintf("%s:%d/%d/%d|%s:%d/%d/%d",
			pair.Local.Address, pair.Local.Port, pair.Local.Protocol, pair.Local.Typ,
			pair.Remote.Address, pair.Remote.Port, pair.Remote.Protocol, pair.Remote.Typ))
	}
	ps.usingTURN = relay
	target := ps.routeBitrate(ps.targetQuality)
	if target <= 0 || target == ps.targetBitrateKbps {
		ps.capLock.Unlock()
		return
	}
	ps.targetBitrateKbps = target
	ps.abr.SetCeiling(target)
	if ps.bitrateCh != nil && ps.applied.FPS > 0 && supportsAdaptiveBitrate(ps.applied.Pipeline) {
		ps.applied.Bitrate = target
		sendLatestBitrate(ps.bitrateCh, target)
		ps.capLock.Unlock()
		a.publishCaptureState(ps, nil)
		return
	}
	running := ps.capDone != nil
	ps.capLock.Unlock()
	if running {
		go a.startCapture(ps, false)
	}
}
