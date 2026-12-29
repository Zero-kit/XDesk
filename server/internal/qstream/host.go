package qstream

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go"

	"xdesk/server/internal/stream"
)

type HostConn struct {
	conn         quic.Connection
	ctrlStream   quic.Stream
	ctrlCh       chan []byte
	onCtrl       func([]byte)
	onInput      func([]byte)
	onClose      func()
	onCongestion func(needIDR bool)
	onHealthy    func()

	audioSeq         atomic.Uint32
	fecMu            sync.Mutex
	fecPrevSeq       uint32
	fecPrevData      []byte
	streamMu         sync.Mutex
	curStream        quic.SendStream
	perFrameStream   atomic.Bool
	awaitingIDR      bool
	recovery         idrRecovery
	videoSent        atomic.Uint64
	videoBytesSent   atomic.Uint64
	slowWriteStreak  int
	lastSlowWrite    time.Time
	lastEarlyCongest time.Time
	lastHealthyTick  time.Time
	writeLatency     stream.LatencyWindow
	ewmaWriteNs      int64
	minWriteNs       int64
	gradWindowStart  time.Time
	gradSamples      int
	gradOverruns     int
	lastGradSample   time.Time

	ctx        context.Context
	cancel     context.CancelFunc
	closedOnce sync.Once
}

func AcceptHost(
	ctx context.Context,
	ln *quic.Listener,
	expectedToken string,
	onCtrl func([]byte),
	onInput func([]byte),
	onClose func(),
) (*HostConn, error) {
	conn, stream, err := AcceptAuthenticated(ctx, ln, expectedToken)
	if err != nil {
		return nil, err
	}

	hCtx, hCancel := context.WithCancel(context.Background())
	hc := &HostConn{
		conn:       conn,
		ctrlStream: stream,
		ctrlCh:     make(chan []byte, 64),
		onCtrl:     onCtrl,
		onInput:    onInput,
		onClose:    onClose,
		ctx:        hCtx,
		cancel:     hCancel,
	}
	go hc.ctrlWriteLoop()
	go hc.ctrlReadLoop()
	go hc.datagramReadLoop()
	return hc, nil
}

// AcceptAuthenticated verifies the peer on its first stream. Callers own that
// stream and the connection on success.
func AcceptAuthenticated(ctx context.Context, ln *quic.Listener, expectedToken string) (quic.Connection, quic.Stream, error) {
	type candidate struct {
		conn   quic.Connection
		stream quic.Stream
	}
	// A speculative dial may reach the listener before the client picks its
	// connection. Bound concurrent authentication so that dial cannot block
	// the chosen connection while waiting for a stream it will never open.
	ctx, cancel := context.WithCancel(ctx)
	slots := make(chan struct{}, 8)
	ready := make(chan candidate)
	acceptErr := make(chan error, 1)
	var pending sync.WaitGroup
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			conn, err := ln.Accept(ctx)
			if err != nil {
				acceptErr <- err
				return
			}
			pending.Add(1)
			go func() {
				defer pending.Done()
				defer func() { <-slots }()
				stream, err := authenticateCandidate(ctx, conn, expectedToken)
				if err != nil {
					_ = conn.CloseWithError(1, "authentication failed")
					return
				}
				select {
				case ready <- candidate{conn, stream}:
				case <-ctx.Done():
					_ = conn.CloseWithError(0, "superseded")
				}
			}()
		}
	}()
	defer func() {
		cancel()
		<-acceptDone
		pending.Wait()
	}()
	for {
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case err := <-acceptErr:
			return nil, nil, err
		case winner := <-ready:
			ackCtx, cancelAck := context.WithTimeout(ctx, 4*time.Second)
			err := exchangeAuth(ackCtx, winner.stream, func() error {
				return WriteFramed(winner.stream, MsgAuthOK, nil)
			})
			cancelAck()
			if err == nil {
				return winner.conn, winner.stream, nil
			}
			_ = winner.conn.CloseWithError(1, "authentication failed")
		}
	}
}

func authenticateCandidate(ctx context.Context, conn quic.Connection, expectedToken string) (quic.Stream, error) {
	authCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	stream, err := conn.AcceptStream(authCtx)
	if err != nil {
		return nil, err
	}
	err = exchangeAuth(authCtx, stream, func() error {
		msgType, tok, err := ReadFramed(stream, 4096)
		if err != nil {
			return err
		}
		if msgType != MsgAuth || subtle.ConstantTimeCompare(tok, []byte(expectedToken)) != 1 {
			return errors.New("unauthorized")
		}
		return nil
	})
	return stream, err
}

func (hc *HostConn) SetOnCongestion(fn func(needIDR bool)) {
	hc.streamMu.Lock()
	hc.onCongestion = fn
	hc.streamMu.Unlock()
}

func (hc *HostConn) SetOnHealthy(fn func()) {
	hc.streamMu.Lock()
	hc.onHealthy = fn
	hc.streamMu.Unlock()
}

func (hc *HostConn) SetPerFrameStream(enabled bool) {
	hc.perFrameStream.Store(enabled)
}

// VideoBytesSent counts encoded video payload after successful frame writes.
// Dropped deltas, cancelled streams and QUIC framing do not contribute.
func (hc *HostConn) VideoBytesSent() uint64 { return hc.videoBytesSent.Load() }

// WriteLatency returns a rolling summary of successful QUIC video frame write durations.
func (hc *HostConn) WriteLatency() stream.LatencySummary { return hc.writeLatency.Snapshot() }

func (hc *HostConn) WriteVideoFrame(annexB []byte, isHEVC bool) error {
	codec := byte(CodecH264)
	if isHEVC {
		codec = CodecH265
	}
	return hc.WriteVideoFrameCodec(annexB, codec, ContainsIDR(annexB, isHEVC))
}

func (hc *HostConn) WriteVideoFrameCodec(annexB []byte, codec byte, isIDR bool) error {
	return hc.WriteTrackedVideo(annexB, codec, isIDR, 0, nil)
}

// WriteTrackedVideo acknowledges only a fully written keyframe, including
// when transient deadlines are intentionally hidden from the encoder.
func (hc *HostConn) WriteTrackedVideo(annexB []byte, codec byte, isIDR bool, framePeriod time.Duration, first *atomic.Bool) error {
	if len(annexB) > MaxVideoFrameSize {
		return fmt.Errorf("video frame exceeds %d bytes", MaxVideoFrameSize)
	}
	if len(annexB) == 0 {
		return nil
	}
	hc.streamMu.Lock()

	if hc.ctx.Err() != nil {
		hc.streamMu.Unlock()
		return hc.ctx.Err()
	}
	if !isIDR && hc.awaitingIDR {
		hc.streamMu.Unlock()
		return nil
	}

	if isIDR {
		hc.recovery.stats.Generated++
	}
	perFrame := hc.perFrameStream.Load()
	if hc.curStream == nil || isIDR || perFrame {
		if hc.curStream != nil {
			_ = hc.curStream.Close()
			hc.curStream = nil
		}
		s, err := hc.conn.OpenUniStream()
		if err != nil {
			hc.streamMu.Unlock()
			return err
		}
		hc.curStream = s
	}

	// Bound write stall per frame to prevent GOP-internal head-of-line queue buildup.
	deadline := 90 * time.Millisecond
	if isIDR {
		deadline = 250 * time.Millisecond
	}
	writeStart := time.Now()
	_ = hc.curStream.SetWriteDeadline(writeStart.Add(deadline))
	if err := WriteFramed(hc.curStream, codec, annexB); err != nil {
		hc.curStream.CancelWrite(0)
		hc.curStream = nil
		firstFailure := !hc.awaitingIDR || hc.recovery.request == nil
		hc.beginWaitLocked(time.Now())
		hc.slowWriteStreak = 0
		hc.lastEarlyCongest = time.Now()
		cb := hc.onCongestion
		hc.streamMu.Unlock()
		if cb != nil {
			go cb(firstFailure)
		}
		// Swallow transient per-frame write deadline timeout so the capture loop
		// keeps running and cuts a fresh IDR on the next frame.
		if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
			return nil
		}
		return err
	}
	if perFrame {
		_ = hc.curStream.Close()
		hc.curStream = nil
	}
	writeEnd := time.Now()
	hc.writeLatency.Record(writeEnd.Sub(writeStart))
	hc.videoBytesSent.Add(uint64(len(annexB)))
	hc.videoSent.Add(1)
	if isIDR {
		hc.recovery.stats.Sent++
		if first != nil {
			first.Store(true)
		}
		hc.endWaitLocked(writeEnd, true)
	}
	earlyCB, healthyCB := hc.videoFeedbackLocked(isIDR, framePeriod, writeStart, writeEnd)
	hc.streamMu.Unlock()
	if earlyCB != nil {
		go earlyCB(false)
	} else if healthyCB != nil {
		go healthyCB()
	}
	return nil
}

// A 9 ms write can fall behind at 120 Hz even though it looks fast at 30 Hz.
// Capture reports the nominal frame period, including on a mostly idle desktop.
// Require back-to-back overruns so isolated updates cannot build a streak.
func (hc *HostConn) videoFeedbackLocked(isIDR bool, framePeriod time.Duration, start, now time.Time) (func(bool), func()) {
	budget := 20 * time.Millisecond
	if framePeriod >= time.Second/144 && framePeriod <= time.Second {
		budget = framePeriod
	}
	elapsed := now.Sub(start)
	if !isIDR {
		if !hc.lastGradSample.IsZero() && start.Sub(hc.lastGradSample) > 250*time.Millisecond {
			hc.gradSamples = 0
			hc.gradOverruns = 0
			hc.gradWindowStart = time.Time{}
			hc.ewmaWriteNs = 0
			hc.minWriteNs = 0
		}
		hc.lastGradSample = now
		if hc.gradWindowStart.IsZero() {
			hc.gradWindowStart = start
		}
		elNs := elapsed.Nanoseconds()
		if hc.ewmaWriteNs == 0 {
			hc.ewmaWriteNs = elNs
			hc.minWriteNs = elNs
		} else {
			hc.ewmaWriteNs = (hc.ewmaWriteNs*7 + elNs) / 8
			if elNs < hc.minWriteNs {
				hc.minWriteNs = elNs
			} else {
				hc.minWriteNs += max(int64(1), (elNs-hc.minWriteNs)/64)
			}
		}
		hc.gradSamples++
		if elapsed > budget {
			hc.gradOverruns++
		}
	}
	if !isIDR && elapsed > budget {
		if hc.slowWriteStreak > 0 && start.Sub(hc.lastSlowWrite) >= budget/2 {
			hc.slowWriteStreak = 0
		}
		hc.lastSlowWrite = now
		hc.slowWriteStreak++
		if hc.slowWriteStreak >= 3 && now.Sub(hc.lastEarlyCongest) >= 1500*time.Millisecond {
			hc.slowWriteStreak = 0
			hc.gradSamples = 0
			hc.gradOverruns = 0
			hc.gradWindowStart = now
			hc.lastEarlyCongest = now
			return hc.onCongestion, nil
		}
		return nil, nil
	}
	hc.slowWriteStreak = 0
	if !isIDR && hc.gradSamples >= 8 && now.Sub(hc.gradWindowStart) >= 250*time.Millisecond {
		minRise := max(int64(6*time.Millisecond), int64(budget/2))
		rising := hc.ewmaWriteNs > int64(budget)*3/4 && hc.ewmaWriteNs-hc.minWriteNs > minRise
		oscillating := hc.gradOverruns*2 >= hc.gradSamples
		if (oscillating || rising) && now.Sub(hc.lastEarlyCongest) >= 1500*time.Millisecond {
			hc.slowWriteStreak = 0
			hc.gradSamples = 0
			hc.gradOverruns = 0
			hc.gradWindowStart = now
			hc.lastEarlyCongest = now
			return hc.onCongestion, nil
		}
	}
	if !isIDR && hc.gradSamples >= 16 {
		hc.gradSamples = 8
		hc.gradOverruns /= 2
		hc.gradWindowStart = start
	}
	if elapsed < min(10*time.Millisecond, budget/2) &&
		now.Sub(hc.lastEarlyCongest) >= 3*time.Second && now.Sub(hc.lastHealthyTick) >= 3*time.Second {
		hc.lastHealthyTick = now
		return nil, hc.onHealthy
	}
	return nil, nil
}

func (hc *HostConn) SendCtrl(payload []byte) bool {
	if len(payload) == 0 || hc.ctx.Err() != nil {
		return false
	}
	cp := append([]byte(nil), payload...)
	select {
	case <-hc.ctx.Done():
		return false
	case hc.ctrlCh <- cp:
		return true
	default:
		return false
	}
}

func (hc *HostConn) SendCtrlReliable(ctx context.Context, payload []byte) bool {
	if len(payload) == 0 || hc.ctx.Err() != nil || ctx.Err() != nil {
		return false
	}
	cp := append([]byte(nil), payload...)
	select {
	case <-hc.ctx.Done():
		return false
	case <-ctx.Done():
		return false
	case hc.ctrlCh <- cp:
		return true
	}
}

func (hc *HostConn) ctrlWriteLoop() {
	for {
		select {
		case <-hc.ctx.Done():
			return
		case msg := <-hc.ctrlCh:
			err := hc.ctrlStream.SetWriteDeadline(time.Now().Add(controlWriteTimeout))
			if err == nil {
				err = WriteFramed(controlFrameWriter{hc.ctrlStream}, MsgCtrl, msg)
			}
			if err != nil {
				hc.Close()
				return
			}
		}
	}
}

func (hc *HostConn) ctrlReadLoop() {
	for {
		msgType, payload, err := ReadFramed(hc.ctrlStream, 1<<20)
		if err != nil {
			hc.Close()
			return
		}
		switch msgType {
		case MsgCtrl:
			if hc.onCtrl != nil {
				hc.onCtrl(payload)
			}
		case MsgInput:
			if hc.onInput != nil {
				hc.onInput(payload)
			}
		}
	}
}

func (hc *HostConn) datagramReadLoop() {
	for {
		pkt, err := hc.conn.ReceiveDatagram(hc.ctx)
		if err != nil {
			return
		}
		if hc.onInput != nil && len(pkt) > 0 {
			hc.onInput(pkt)
		}
	}
}

func (hc *HostConn) Close() {
	notify := false
	hc.closedOnce.Do(func() {
		notify = true
		hc.cancel()
		// Unblock a flow-controlled Write before waiting for streamMu.
		_ = hc.conn.CloseWithError(0, "closed")
		hc.streamMu.Lock()
		hc.endWaitLocked(time.Now(), false)
		if hc.curStream != nil {
			hc.curStream.CancelWrite(0)
			hc.curStream = nil
		}
		hc.streamMu.Unlock()
	})
	// Peer teardown may call Close again. Never invoke it under sync.Once.
	if notify && hc.onClose != nil {
		hc.onClose()
	}
}
