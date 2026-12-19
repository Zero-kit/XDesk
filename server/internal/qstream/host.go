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
)

type HostConn struct {
	conn       quic.Connection
	ctrlStream quic.Stream
	ctrlCh     chan []byte
	onCtrl       func([]byte)
	onInput      func([]byte)
	onClose      func()
	onCongestion func()

	audioSeq    atomic.Uint32
	streamMu    sync.Mutex
	curStream   quic.SendStream
	awaitingIDR bool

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
	for {
		conn, err := ln.Accept(ctx)
		if err != nil {
			return nil, err
		}
		authCtx, authCancel := context.WithTimeout(ctx, 4*time.Second)
		stream, err := conn.AcceptStream(authCtx)
		if err != nil {
			authCancel()
			_ = conn.CloseWithError(1, "auth timeout")
			continue
		}
		err = exchangeAuth(authCtx, stream, func() error {
			msgType, tok, err := ReadFramed(stream, 4096)
			if err != nil {
				return err
			}
			if msgType != MsgAuth || subtle.ConstantTimeCompare(tok, []byte(expectedToken)) != 1 {
				return errors.New("unauthorized")
			}
			return WriteFramed(stream, MsgAuthOK, nil)
		})
		authCancel()
		if err != nil {
			_ = conn.CloseWithError(1, "unauthorized")
			continue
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
}

func (hc *HostConn) SetOnCongestion(fn func()) {
	hc.streamMu.Lock()
	hc.onCongestion = fn
	hc.streamMu.Unlock()
}

func (hc *HostConn) WriteVideoFrame(annexB []byte, isHEVC bool) error {
	codec := byte(CodecH264)
	if isHEVC {
		codec = CodecH265
	}
	return hc.WriteVideoFrameCodec(annexB, codec, ContainsIDR(annexB, isHEVC))
}

func (hc *HostConn) WriteVideoFrameCodec(annexB []byte, codec byte, isIDR bool) error {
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

	if hc.curStream == nil || isIDR {
		if hc.curStream != nil {
			hc.curStream.CancelWrite(0)
			hc.curStream = nil
		}
		s, err := hc.conn.OpenUniStream()
		if err != nil {
			hc.streamMu.Unlock()
			return err
		}
		hc.curStream = s
		hc.awaitingIDR = false
	}

	// Bound write stall per frame to prevent GOP-internal head-of-line queue buildup.
	deadline := 90 * time.Millisecond
	if isIDR {
		deadline = 250 * time.Millisecond
	}
	_ = hc.curStream.SetWriteDeadline(time.Now().Add(deadline))
	if err := WriteFramed(hc.curStream, codec, annexB); err != nil {
		hc.curStream.CancelWrite(0)
		hc.curStream = nil
		hc.awaitingIDR = true
		cb := hc.onCongestion
		hc.streamMu.Unlock()
		if cb != nil {
			go cb()
		}
		// Swallow transient per-frame write deadline timeout so the capture loop
		// keeps running and cuts a fresh IDR on the next frame.
		if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
			return nil
		}
		return err
	}
	hc.streamMu.Unlock()
	return nil
}

func (hc *HostConn) SendCtrl(payload []byte) {
	if len(payload) == 0 {
		return
	}
	cp := append([]byte(nil), payload...)
	select {
	case <-hc.ctx.Done():
	case hc.ctrlCh <- cp:
	default:
	}
}

func (hc *HostConn) ctrlWriteLoop() {
	for {
		select {
		case <-hc.ctx.Done():
			return
		case msg := <-hc.ctrlCh:
			if err := WriteFramed(hc.ctrlStream, MsgCtrl, msg); err != nil {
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
