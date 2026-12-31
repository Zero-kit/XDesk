//go:build windows

package decoder

import (
	"fmt"
	"unsafe"

	"xdesk/server/internal/wincom"
)

type mftOutputDataBuffer struct {
	DwStreamID uint32
	PSample    *wincom.Object
	DwStatus   uint32
	PEvents    *wincom.Object
}

const (
	TransformNeedInput  uint32 = 601
	TransformHaveOutput uint32 = 602
)

// PollEvent reads one pending async notification without blocking the UI.
// Zero means the event queue is empty.
func (d *Transform) PollEvent() (uint32, error) {
	if c := d.eventCallback; c != nil {
		kind, err, received := c.next()
		if !received {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		if err := c.arm(); err != nil {
			// There is no subscription pending after BeginGetEvent fails.
			c.stop()
			d.eventCallback = nil
		}
		return kind, nil
	}
	const noEvents = uint32(0xc00d3e80)
	var ev *wincom.Object
	hr := d.events.Call(3, uint32(1), unsafe.Pointer(&ev)) // IMFMediaEventGenerator::GetEvent(NO_WAIT)
	if uint32(hr) == noEvents {
		return 0, nil
	}
	if err := wincom.CheckHR("GetEvent", hr); err != nil {
		return 0, err
	}
	if ev == nil {
		return 0, fmt.Errorf("GetEvent returned no event")
	}
	defer ev.Release()
	return mftEventType(ev)
}

func mftEventType(ev *wincom.Object) (uint32, error) {
	var kind uint32
	if err := ev.Invoke("GetType", 33, unsafe.Pointer(&kind)); err != nil {
		return 0, err
	}
	return kind, nil
}

// Feed copies one compressed access unit. Synchronous decoders can require
// the caller to drain pending output before accepting the same sample.
func (d *Transform) Feed(annexB []byte, framePTS *int64, drain func()) error {
	var sample, buf *wincom.Object
	hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample)))
	if err := wincom.CheckHR("MFCreateSample", hr); err != nil {
		return err
	}
	defer sample.Release()

	hr, _, _ = procMFCreateMemoryBuffer.Call(uintptr(len(annexB)), uintptr(unsafe.Pointer(&buf)))
	if err := wincom.CheckHR("MFCreateMemoryBuffer", hr); err != nil {
		return err
	}
	defer buf.Release()

	var ptr *byte
	if err := buf.Invoke("Lock", 3, unsafe.Pointer(&ptr), 0, 0); err != nil {
		return err
	}
	copy(unsafe.Slice(ptr, len(annexB)), annexB)
	buf.Call(4) // Unlock
	if err := buf.Invoke("SetCurrentLength", 6, uint32(len(annexB))); err != nil {
		return err
	}
	if err := sample.Invoke("AddBuffer", 42, buf); err != nil {
		return err
	}
	sample.Call(36, *framePTS)
	sample.Call(38, int64(166667))
	*framePTS += 166667

	hr = d.mft.Call(24, uint32(0), sample, uint32(0))
	if uint32(hr) == 0xc00d36b5 && !d.Async() { // MF_E_NOTACCEPTING
		drain()
		hr = d.mft.Call(24, uint32(0), sample, uint32(0))
	}
	return wincom.CheckHR("ProcessInput", hr)
}

type OutputState uint8

const (
	NoOutput OutputState = iota
	SampleReady
	StreamChanged
)

// Drain presents a borrowed sample before releasing the output buffers.
// A format change renegotiates the output before the next sample is read.
func (d *Transform) Drain(present func(*wincom.Object)) (OutputState, error) {
	var out mftOutputDataBuffer
	var allocSample *wincom.Object
	if d.info.DwFlags&0x300 == 0 {
		size := d.info.CbSize
		if size < 4<<20 {
			size = 4 << 20
		}
		var s, b *wincom.Object
		if hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&s))); int32(hr) < 0 || s == nil {
			return NoOutput, nil
		}
		if hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(size), uintptr(unsafe.Pointer(&b))); int32(hr) < 0 || b == nil {
			s.Release()
			return NoOutput, nil
		}
		s.Call(42, b)
		b.Release()
		out.PSample = s
		allocSample = s
	}

	var status uint32
	hr := d.mft.Call(25, uint32(0), uint32(1), unsafe.Pointer(&out), unsafe.Pointer(&status))
	if out.PEvents != nil {
		out.PEvents.Release()
	}
	if allocSample != nil {
		defer allocSample.Release()
	}
	if out.PSample != nil && out.PSample != allocSample {
		defer out.PSample.Release()
	}

	switch uint32(hr) {
	case 0xc00d6d72: // MF_E_TRANSFORM_NEED_MORE_INPUT
		return NoOutput, nil
	case 0xc00d6d61: // MF_E_TRANSFORM_STREAM_CHANGE
		if err := selectDecoderOutput(d.mft, d.chroma444, d.hdr10); err != nil {
			return NoOutput, err
		}
		if err := d.getMFTOutputInfo(d.mft, d.hdr10); err != nil {
			return NoOutput, err
		}
		return StreamChanged, nil
	}
	if err := wincom.CheckHR("ProcessOutput", hr); err != nil {
		return NoOutput, err
	}
	if out.PSample != nil {
		present(out.PSample)
	}
	return SampleReady, nil
}
