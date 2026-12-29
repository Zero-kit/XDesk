package hostagent

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/hostagent/filetransfer"
	"xdesk/server/internal/hostagent/gamepad"
	hostinput "xdesk/server/internal/hostagent/input"
	"xdesk/server/internal/hostagent/terminal"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"

	"xdesk/server/internal/hostagent/adaptation"
)

type peerSession struct {
	privacyChanging     atomic.Bool
	portal              atomic.Pointer[portalInput]
	pc                  *webrtc.PeerConnection // initialized before attachment and never replaced
	cancel              context.CancelFunc
	ctrlCh              *webrtc.DataChannel
	ctrlLock            sync.Mutex
	relayWS             *websocket.Conn
	relayCtrlCh         chan []byte
	quicConn            *qstream.HostConn
	quicClose           func()
	videoSent           atomic.Uint64
	videoBytesSent      atomic.Uint64
	recoveryID          string
	keysGenerated       atomic.Uint64
	keysSent            atomic.Uint64
	videoTrack          SampleWriter
	audioTrack          SampleWriter
	audioMuted          atomic.Bool
	standby             atomic.Bool
	probing             atomic.Bool
	handoverFrom        *peerSession // set before the candidate is attached
	handoverTo          *peerSession // guarded by Agent.extension.mu
	audioFailed         atomic.Bool
	audioOnce           sync.Once
	audioChange         chan struct{}
	captureAudioChange  chan struct{}
	rootCtx             context.Context
	capCancel           context.CancelFunc
	capDone             chan struct{}
	firstFrame          *atomic.Bool
	capLock             sync.Mutex
	captureStateSend    sync.Mutex // serializes publication without holding capLock
	switchLock          sync.Mutex
	migratingFrom       uint32 // guarded by switchLock, zero for unrelated sessions
	nextDisplayRecovery time.Time
	applied             capture.State
	targetQuality       string
	targetCodec         string
	autoAV1             bool
	hdr10               bool
	extending           atomic.Bool
	manualDisplays      sync.Map
	activeDisplayID     uint32
	keyframes           chan struct{}
	bitrateCh           chan int
	abr                 *adaptation.Controller
	remoteCursor        bool
	cursorOverlay       bool
	cursorAckPending    atomic.Bool
	cursorOverlayRev    uint64
	cursorPositionSend  sync.Mutex
	chroma444           bool
	hevcHint            *bool
	lastKey             time.Time
	lastRestart         time.Time
	background          bool
	targetFPS           int
	targetBitrateKbps   int
	requestedKbps       int // before the selected ICE route cap, protected by capLock
	usingTURN           bool
	clipMu              sync.Mutex
	clipMode            string
	clipChanged         chan struct{}
	lastClipHash        string
	lastClipImgHash     string
	clipImgAsm          stream.ClipboardImageAssembler
	fileClipboard       *stream.ClipboardLink
	fileClipboardMu     sync.Mutex
	headless            bool
	toolMode            string
	files               *filetransfer.Session
	terminal            *terminal.Manager
	pointer             hostinput.PointerOrder
	wheelX, wheelY      int
	pointerMu           sync.Mutex // serialize a positioned button event with input-rt motion
	gamepadMu           sync.Mutex
	gamepadSeq          [4]uint32
	pads                *gamepad.Client
	activeGamepads      atomic.Uint32
	lastKeyMs           atomic.Int64
}

func (ps *peerSession) resetGamepads() {
	ps.resetGamepadSlots(0, true)
}

func (ps *peerSession) resetGamepadsThrough(seq uint32) {
	ps.resetGamepadSlots(seq, false)
}

// Local teardown bypasses ordering. A remote reset can arrive after a newer
// button press on the real-time channel, so check each slot independently.
func (ps *peerSession) resetGamepadSlots(seq uint32, force bool) {
	ps.gamepadMu.Lock()
	defer ps.gamepadMu.Unlock()
	ps.resetGamepadSlotsLocked(seq, force)
}

func (ps *peerSession) resetGamepadSlotsLocked(seq uint32, force bool) {
	for i := 0; i < 4; i++ {
		if !force && !ps.acceptGamepad(i, seq) {
			continue
		}
		ps.activeGamepads.And(^(uint32(1) << i))
		if ps.pads != nil {
			ps.pads.Release(i)
		}
	}
}

func (a *Agent) shutdownPeer(ps *peerSession) {
	ps.cancel()
	a.inputs.release(ps)
	ps.stopFileClipboard()
	ps.resetGamepads()
	if ps.terminal != nil {
		ps.terminal.CloseAll()
	}
	if ps.files != nil {
		ps.files.Close()
	}
	ps.capLock.Lock()
	prevCancel := ps.capCancel
	prevDone := ps.capDone
	ps.capCancel = nil
	ps.capDone = nil
	ps.capLock.Unlock()
	if prevCancel != nil {
		prevCancel()
		if prevDone != nil {
			select {
			case <-prevDone:
			case <-time.After(500 * time.Millisecond):
			}
		}
	}

	if pc := ps.pc; pc != nil {
		// Detach transport cleanup from signaling. A stalled ICE teardown must
		// not prevent hangups, offers or shutdown of other sessions.
		go func() { _ = pc.Close() }()
	}
	if ps.relayWS != nil {
		_ = ps.relayWS.Close()
	}
	if ps.quicConn != nil {
		ps.quicConn.Close()
	}
	if ps.quicClose != nil {
		ps.quicClose()
	}
}

func (ps *peerSession) sendControl(ctx context.Context, payload []byte, binary, reliable bool) bool {
	if ps.assistance() && !assistanceReply(payload, binary) {
		return false
	}
	if ctx == nil {
		ctx = ps.rootCtx
		if ctx == nil {
			ctx = context.Background()
		}
	}
	if ctx.Err() != nil {
		return false
	}
	if ps.quicConn != nil {
		if !reliable {
			return ps.quicConn.SendCtrl(payload)
		}
		sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return ps.quicConn.SendCtrlReliable(sendCtx, payload)
	}
	if ps.relayCtrlCh != nil {
		pkt := make([]byte, 1+len(payload))
		pkt[0] = 0x03
		copy(pkt[1:], payload)
		select {
		case ps.relayCtrlCh <- pkt:
			return true
		default:
			if !reliable {
				return false
			}
		}
		select {
		case ps.relayCtrlCh <- pkt:
			return true
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
			// The writer also has a 10s deadline. A stalled ordered stream
			// cannot continue with a missing frame.
			if ps.cancel != nil {
				ps.cancel()
			}
			if ps.relayWS != nil {
				_ = ps.relayWS.Close()
			}
		}
		return false
	}
	ps.ctrlLock.Lock()
	ch := ps.ctrlCh
	ps.ctrlLock.Unlock()
	if ch == nil {
		return false
	}
	if binary {
		return ch.Send(payload) == nil
	}
	return ch.SendText(string(payload)) == nil
}
