//go:build windows

package viewer

import (
	"log"
	"time"

	"golang.org/x/sys/windows"
	"xdesk/server/internal/diagnostics"
	"xdesk/server/internal/wincom"
)

const frameLatencyWaitable = 0x40 // DXGI_SWAP_CHAIN_FLAG_FRAME_LATENCY_WAITABLE_OBJECT

var iidSwapChain2 = wincom.GUID{Data1: 0xa8be2ac4, Data2: 0x199f, Data3: 0x4946, Data4: [8]byte{0xb3, 0x31, 0x79, 0x59, 0x9f, 0xb9, 0x8d, 0xe7}}

type frameWaitState uint8

const (
	waitNormal frameWaitState = iota
	waitRetry
	waitPolling
)

// Only the renderer owns the textures and calls Present. Waiting for DXGI
// must not stall MFT input. A newer decoded image overwrites the same private
// texture while waiting, never a reference sample still owned by the decoder.
type winPacer struct {
	flags        uint32
	handle       windows.Handle
	wake         chan bool
	credit       bool // DXGI signalled but no Present consumed the signal
	state        frameWaitState
	nextFallback time.Time
	fallbackWake <-chan time.Time
	pending      bool
	path         string
	w, h         uint32
}

func (p *winPacer) paced() bool {
	return p.handle != 0 && p.state == waitNormal
}

func pacingFlags() uint32 {
	if diagnostics.Value("XDESK_WIN_PACING") == "0" {
		return 0
	}
	return frameLatencyWaitable
}

func (p *winPacer) init(chain *wincom.Object, flags uint32) {
	p.flags = flags // ResizeBuffers must preserve the creation flags even on fallback.
	if flags == 0 {
		return
	}
	chain2, err := chain.QueryInterface(&iidSwapChain2)
	if err != nil {
		return
	}
	defer chain2.Release()
	if err := chain2.Invoke("SetMaximumFrameLatency", 31, 1); err != nil {
		return
	}
	p.handle = windows.Handle(chain2.Call(33)) // GetFrameLatencyWaitableObject
}

func (p *winPacer) close() {
	if p.wake != nil {
		<-p.wake
	}
	if p.handle != 0 {
		windows.CloseHandle(p.handle)
	}
	*p = winPacer{}
}

func (r *winRenderer) finishFrameWait(ok bool) {
	p := &r.pacer
	p.wake = nil
	p.credit = ok && !p.pending
	if ok || p.handle == 0 {
		if p.state == waitPolling && ok {
			p.fallbackWake = nil
			p.nextFallback = time.Time{}
			r.queue.SetWindowsPacing(true)
			log.Print("[viewer/win] frame wait restored")
		}
		p.state = waitNormal
		return
	}
	if p.state == waitNormal {
		// A single missed signal during handover must not disable pacing
		// for the lifetime of an otherwise healthy swap chain.
		p.state = waitRetry
		log.Print("[viewer/win] frame wait unavailable, retrying on next frame")
		return
	}
	log.Print("[viewer/win] repeated frame wait failure, reverting to immediate presentation")
	p.state = waitPolling
	r.queue.SetWindowsPacing(false)
}

func (r *winRenderer) readyToPresent() bool {
	p := &r.pacer
	if p.handle == 0 {
		return true
	}
	if p.credit {
		p.credit = false
		return true
	}
	if p.wake != nil {
		// A busy decoder may keep winning the render loop's select even
		// after DXGI wakes. Use the completed wait for this latest picture.
		select {
		case ok := <-p.wake:
			r.finishFrameWait(ok)
			return true
		default:
			return false
		}
	}
	status, err := windows.WaitForSingleObject(p.handle, 0)
	// Never start another blocking wait or consume a signal twice while probing.
	if p.state == waitPolling && (err != nil || status != windows.WAIT_OBJECT_0) {
		// Present(0) on every input frame can flood the GPU while DXGI
		// isn't pacing us. Keep decoding and coalesce until the deadline.
		// A real signal always wins, including when a timer is armed.
		if delay := time.Until(p.nextFallback); delay > 0 {
			if p.fallbackWake == nil {
				p.fallbackWake = time.After(delay)
			}
			return false
		}
		p.fallbackWake = nil
		return true
	}
	if err != nil || status != uint32(windows.WAIT_TIMEOUT) {
		r.finishFrameWait(err == nil && status == windows.WAIT_OBJECT_0)
		return true
	}
	// At most one bounded wait per renderer. Wake even for a final static frame.
	p.wake = make(chan bool, 1)
	go func(handle windows.Handle, result chan<- bool) {
		status, err := windows.WaitForSingleObject(handle, 80)
		result <- err == nil && status == windows.WAIT_OBJECT_0
	}(p.handle, p.wake)
	return false
}

func (r *winRenderer) flushPresentation() {
	p := &r.pacer
	if !p.pending {
		return
	}
	p.pending = false
	if r.gpuLost || r.mftOutputFailed || (r.sess != nil && !r.sess.routed().live(r.mftOwner)) {
		// The route can change after the wait but before the decoder resets.
		p.credit = p.paced()
		return
	}
	if !r.drawNV12() {
		return
	}
	if p.state == waitPolling {
		p.nextFallback = time.Now().Add(time.Second / 60)
	}
	if p.path == "" {
		return
	} // redraws don't count as new video
	if r.presentedCount == 0 {
		log.Printf("[viewer/win] first frame presented via %s (%dx%d) paced=%t", p.path, p.w, p.h, p.paced())
	}
	r.presentedCount++
	if r.sess != nil {
		r.sess.routed().presentedWithHDR10(r.mftOwner, r.mftCodec, r.mftHDR10)
	}
}
