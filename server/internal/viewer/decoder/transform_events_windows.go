//go:build windows

package decoder

import (
	"log"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"xdesk/server/internal/wincom"
)

var (
	iidMFTIUnknown      = wincom.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidMFTAsyncCallback = wincom.GUID{
		Data1: 0xa27003cf, Data2: 0x2354, Data3: 0x4f2a, Data4: [8]byte{0x8d, 0x6a, 0xab, 0x7c, 0xff, 0x15, 0x43, 0x7e},
	}
	iidMFTShutdown = wincom.GUID{
		Data1: 0x97ec2ea4, Data2: 0x0e42, Data3: 0x4937, Data4: [8]byte{0x97, 0xac, 0x9d, 0x6d, 0x32, 0x88, 0x24, 0xe1},
	}
	mftCallbacks     sync.Map // Roots each callback until the final COM Release.
	mftCallbackInit  sync.Once
	mftCallbackTable [5]uintptr
)

type mftEventCallback struct {
	vtbl      *[5]uintptr
	refs      atomic.Int32
	pin       runtime.Pinner
	mu        sync.Mutex
	generator *wincom.Object
	ready     chan struct{}
	event     uint32
	err       error
	received  bool
}

func newMFTEventCallback(generator *wincom.Object) *mftEventCallback {
	mftCallbackInit.Do(func() {
		mftCallbackTable = [5]uintptr{
			syscall.NewCallback(func(c *mftEventCallback, iid *wincom.GUID, out *unsafe.Pointer) uintptr {
				if iid == nil || out == nil {
					return 0x80004003 // E_POINTER
				}
				*out = nil
				if *iid != iidMFTIUnknown && *iid != iidMFTAsyncCallback {
					return 0x80004002 // E_NOINTERFACE
				}
				c.refs.Add(1)
				*out = unsafe.Pointer(c)
				return 0
			}),
			syscall.NewCallback(func(c *mftEventCallback) uintptr { return uintptr(c.refs.Add(1)) }),
			syscall.NewCallback(func(c *mftEventCallback) uintptr { return c.release() }),
			syscall.NewCallback(func(_ *mftEventCallback, _, _ uintptr) uintptr { return 0x80004001 }), // E_NOTIMPL
			syscall.NewCallback(func(c *mftEventCallback, result *wincom.Object) uintptr {
				c.receive(result)
				return 0
			}),
		}
	})
	c := &mftEventCallback{vtbl: &mftCallbackTable, generator: generator, ready: make(chan struct{}, 1)}
	c.refs.Store(1)
	c.pin.Pin(c)
	mftCallbacks.Store(c, struct{}{})
	return c
}

func (c *mftEventCallback) release() uintptr {
	refs := c.refs.Add(-1)
	if refs == 0 {
		mftCallbacks.Delete(c)
		c.pin.Unpin()
	}
	return uintptr(refs)
}

// COM invokes this on its work queue. Only EndGetEvent executes here;
// decoder processing and resource ownership stay on the render goroutine.
func (c *mftEventCallback) receive(result *wincom.Object) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generator == nil {
		return
	}
	event, err := c.generator.GetObject("EndGetEvent", 5, result)
	if err == nil {
		c.event, err = mftEventType(event)
		event.Release()
	}
	c.err, c.received = err, true
	select {
	case c.ready <- struct{}{}:
	default:
	}
}

// Only the render goroutine starts requests. It arms a new request after
// consuming the previous completion, so the callback needs just one slot.
func (c *mftEventCallback) arm() error {
	return c.generator.Invoke("BeginGetEvent", 4, unsafe.Pointer(c), 0)
}

func (c *mftEventCallback) next() (uint32, error, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.received {
		return 0, nil, false
	}
	select {
	case <-c.ready:
	default:
	}
	c.received = false
	return c.event, c.err, true
}

func (c *mftEventCallback) stop() {
	c.mu.Lock()
	c.generator = nil
	c.mu.Unlock()
	c.release()
}

func (d *Transform) enableEventWake() {
	if d.events == nil || os.Getenv("XDESK_MFT_EVENT_WAKE") != "1" {
		return
	}
	shutdown, err := d.mft.QueryInterface(&iidMFTShutdown)
	if err != nil {
		return
	}
	callback := newMFTEventCallback(d.events)
	if err := callback.arm(); err != nil {
		callback.stop()
		shutdown.Release()
		log.Printf("[viewer/win] MFT event subscription unavailable: %v", err)
		return
	}
	d.eventCallback, d.eventShutdown = callback, shutdown
}

// EventWake is non-nil only while using the platform callback.
func (d *Transform) EventWake() <-chan struct{} {
	if d == nil || d.eventCallback == nil {
		return nil
	}
	return d.eventCallback.ready
}
