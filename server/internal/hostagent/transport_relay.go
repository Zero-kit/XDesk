package hostagent

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"runtime"
	"time"
	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/relaywire"

	"xdesk/server/internal/messages"
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"

	"xdesk/server/internal/hostagent/adaptation"
)

func (a *Agent) handleRelayRequest(slot *peerSlot, env signalingEnvelope) {
	rootCtx := slot.ctx
	assist := assistanceID(slot.session)
	if rootCtx.Err() != nil || slot.session != env.SessionID ||
		assist && (!slot.assistanceApproved || !validAssistanceRequest(env)) {
		return
	}

	mode, valid := stream.RelayTool(env.Payload)
	if !valid {
		return
	}
	headless := mode != ""
	scope := mode
	if !headless {
		scope = "desktop"
	}
	key := a.cfg.EndpointKey
	if assist {
		var err error
		key, err = endpointkey.Assistance(key, env.SessionID, time.Now())
		if err != nil {
			return
		}
	}

	relayURL := stream.RelayURL(a.cfg.ServerURL, env.SessionID, "host")
	hdr := http.Header{"Authorization": {"Bearer " + a.token}}

	conn, response, err := stream.WSDialerForURL(relayURL).DialContext(rootCtx, relayURL, hdr)
	if err != nil {
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		log.Printf("[ws-relay] host dial failed session=%q mode=%s status=%d reason=%s", env.SessionID, mode, status, stream.WSFailure(err))
		return
	}

	secure, err := relaywire.Connect(rootCtx, conn, scope+"/"+env.SessionID, true, key)
	if err != nil {
		if headless {
			log.Printf("[ws-relay] host handshake failed session=%q mode=%s reason=%s", env.SessionID, mode, stream.WSFailure(err))
		}
		conn.Close()
		return
	}
	sessCtx, cancel := context.WithCancel(rootCtx)
	ctrlCh := make(chan []byte, 128)
	var videoCh, audioCh chan relayFrame
	var wsVideo *wsSampleWriter
	var videoTrack, audioTrack SampleWriter
	var abr *adaptation.Controller
	if !headless {
		videoCh = make(chan relayFrame, stream.RelayVideoQueueFrames)
		now := time.Now()
		wsVideo = &wsSampleWriter{ctx: sessCtx, ch: videoCh, frameType: stream.RelayVideo, startTime: now}
		videoTrack = wsVideo
		if !assist {
			audioCh = make(chan relayFrame, 4)
			audioTrack = &wsSampleWriter{ctx: sessCtx, ch: audioCh, frameType: stream.RelayAudio, startTime: now}
		}
		abr = adaptation.New(a.cfg.BitrateKbps)
	}
	ps := &peerSession{
		recoveryID:         env.SessionID,
		audioChange:        make(chan struct{}, 1),
		captureAudioChange: make(chan struct{}, 1),
		cancel:             cancel,
		rootCtx:            sessCtx,
		relayWS:            conn,
		relayCtrlCh:        ctrlCh,
		videoTrack:         videoTrack,
		audioTrack:         audioTrack,
		abr:                abr,
		headless:           headless,
		toolMode:           mode,
	}

	if assist {
		ps.targetCodec = codecH264
		ps.audioMuted.Store(true)
		ps.setClipboardMode("off")
	}
	if wsVideo != nil {
		wsVideo.refresh = func(r stream.RelayRefresh) { a.recoverRelayVideo(ps, r == stream.RelayCongested) }
		wsVideo.keys = &ps.keysGenerated
		wsVideo.standby = &ps.standby
	}
	if !a.attachPeer(slot, ps) {
		return
	}

	log.Printf("[ws-relay] host connected peer=%s session=%s mode=%s", env.From, env.SessionID, mode)

	if reason := a.toolDenied(mode); reason != "" {
		a.auditTool(ps, mode+".denied")
		b, _ := messages.Marshal(map[string]any{"type": "session.denied", "error": reason})
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if secure.WriteMessage(websocket.BinaryMessage, append([]byte{stream.RelayControl}, b...)) == nil {
			// Give the controller time to consume the denial before the relay closes both sockets.
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			_, _, _ = secure.ReadMessage()
		}
		a.retirePeer(slot)
		return
	}

	go func() {
		writeBin := func(msg []byte) bool {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			err := secure.WriteMessage(websocket.BinaryMessage, msg)
			if err != nil && headless && sessCtx.Err() == nil {
				log.Printf("[ws-relay] host write ended session=%q mode=%s reason=%s", env.SessionID, mode, stream.WSFailure(err))
			}
			return err == nil
		}
		for {
			// Control and audio must not wait behind a backlog of pictures.
			var frame relayFrame
			select {
			case <-sessCtx.Done():
				return
			case msg := <-ctrlCh:
				frame.data = msg
			case frame = <-audioCh:
			default:
				select {
				case <-sessCtx.Done():
					return
				case msg := <-ctrlCh:
					frame.data = msg
				case frame = <-audioCh:
				case frame = <-videoCh:
					if !wsVideo.takeVideo(frame, time.Now()) {
						continue
					}
				}
			}
			if !frame.at.IsZero() && (ps.standby.Load() ||
				frame.data[0] == stream.RelayAudio && (ps.audioMuted.Load() || time.Since(frame.at) > 80*time.Millisecond)) {
				continue
			}
			if sessCtx.Err() != nil || !writeBin(frame.data) {
				a.retirePeer(slot)
				return
			}
			frame.sent(ps)
		}
	}()

	if headless {
		readyMsg, _ := json.Marshal(map[string]any{
			"type": "session.ready",
			"mode": mode,
			"os":   runtime.GOOS,
		})
		a.sendCtrlJSON(ps, readyMsg)
	} else if assist {
		// Screen video only. No audio, clipboard watcher, cursor sampler,
		// automatic privacy mode or media settings from the remote side.
		a.startCapture(ps, true)
	} else {
		a.muteFor(slot)
		a.seedRelayMedia(ps, env.Payload)
		a.startCapture(ps, true)
		if ps.audioTrack != nil {
			ps.audioOnce.Do(func() { go ps.runAudio(sessCtx) })
		}
		go a.runSmartMouseLoop(sessCtx, ps)
		go a.runClipboardSyncLoop(sessCtx, ps)
	}

	read := secure.ReadMessage
	for {
		_, data, err := read()
		if err != nil {
			if headless && sessCtx.Err() == nil {
				log.Printf("[ws-relay] host read ended session=%q mode=%s reason=%s", env.SessionID, mode, stream.WSFailure(err))
			}
			a.retirePeer(slot)
			return
		}
		if len(data) < 2 {
			continue
		}
		switch data[0] {
		case stream.RelayInput:
			if !headless {
				ps.handleInputPacket(data[1:])
			}
		case stream.RelayControl:
			a.handleControlPacket(ps, data[1:])
		}
	}
}
