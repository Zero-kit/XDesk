package hostagent

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
)

type peerSession struct {
	pc                  *webrtc.PeerConnection
	cancel              context.CancelFunc
	ctrlCh              *webrtc.DataChannel
	ctrlLock            sync.Mutex
	relayWS             *websocket.Conn
	relayCtrlCh         chan []byte
	quicConn            *qstream.HostConn
	quicClose           func()
	videoSent           atomic.Uint64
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
	switchLock          sync.Mutex
	migratingFrom       uint32 // guarded by switchLock, zero for unrelated sessions
	nextDisplayRecovery time.Time
	applied             captureState
	targetQuality       string
	targetCodec         string
	extending           atomic.Bool
	manualDisplays      sync.Map
	activeDisplayID     uint32
	keyframes           chan struct{}
	bitrateCh           chan int
	abr                 *hostABR
	remoteCursor        bool
	chroma444           bool
	wsHEVC              bool
	lastKey             time.Time
	lastRestart         time.Time
	background          bool
	targetFPS           int
	targetBitrateKbps   int
	requestedKbps       int // before the selected ICE route cap, protected by capLock
	usingTURN           bool
	clipMu              sync.Mutex
	lastClipHash        string
	lastClipImgHash     string
	clipImgAsm          clipboardImageAssembler
	fileClipboard       *stream.ClipboardLink
	fileClipboardMu     sync.Mutex
	headless            bool
	toolMode            string
	fileRecv            fileReceiver
	fsCancelMu          sync.Mutex
	fsCancels           map[string]context.CancelFunc
	fsRates             map[string]int
	ptyMu               sync.Mutex
	ptys                map[string]*ptySession
	activeGamepads      atomic.Uint32
	lastKeyMs           atomic.Int64
	lastMenuKeyMs       atomic.Int64
}

func (ps *peerSession) resetGamepads() {
	mask := ps.activeGamepads.Swap(0)
	for i := 0; i < 4; i++ {
		if mask&(1<<uint(i)) != 0 {
			InjectGamepadState(i, 0, 0, 0, 0, 0, 0, 0)
		}
	}
}

func (ps *peerSession) shutdown() {
	ps.cancel()
	ps.stopFileClipboard()
	ps.resetGamepads()
	ps.closeAllPTYs()
	ps.fileRecv.close()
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
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if ps.quicConn != nil {
		if !reliable {
			return ps.quicConn.SendCtrl(payload)
		}
		if ctx == nil {
			ctx = ps.rootCtx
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
			ps.cancel()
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
