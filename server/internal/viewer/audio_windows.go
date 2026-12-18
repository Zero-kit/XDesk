//go:build windows

package viewer

import (
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type winAudioRing struct {
	mu   sync.Mutex
	buf  []int16
	r, w int
	used int
}

func newWinAudioRing(capacity int) *winAudioRing {
	return &winAudioRing{buf: make([]int16, capacity)}
}

func (r *winAudioRing) reset() {
	r.mu.Lock()
	r.r, r.w, r.used = 0, 0, 0
	r.mu.Unlock()
}

func (r *winAudioRing) push(samples []int16) {
	if len(samples) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	capN := len(r.buf)
	if len(samples) >= capN {
		samples = samples[len(samples)-capN:]
		r.r, r.w, r.used = 0, 0, 0
	}
	// Keep latency bounded: drop oldest if buffer would overflow.
	if r.used+len(samples) > capN {
		drop := r.used + len(samples) - capN
		r.r = (r.r + drop) % capN
		r.used -= drop
	}
	for _, s := range samples {
		r.buf[r.w] = s
		r.w = (r.w + 1) % capN
	}
	r.used += len(samples)
}

func (r *winAudioRing) popInto(dst []int16) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(dst)
	if n > r.used {
		n = r.used
	}
	capN := len(r.buf)
	for i := 0; i < n; i++ {
		dst[i] = r.buf[r.r]
		r.r = (r.r + 1) % capN
	}
	r.used -= n
	return n
}

var (
	winAudioOnce sync.Once
	// ~120ms @ 48kHz stereo = 48000 * 2 * 0.12 = 11520 int16 samples
	winAudioBuf    = newWinAudioRing(11520)
	winAudioStop   = make(chan struct{})
	winAudioClosed atomic.Bool
	winAudioPlayed atomic.Bool
)

func startWinAudioLoop() {
	winAudioOnce.Do(func() {
		go runWinWASAPIRenderLoop()
	})
}

func stopWinAudioLoop() {
	if winAudioClosed.CompareAndSwap(false, true) {
		close(winAudioStop)
	}
}

func PlayNativePCM(pcm []int16) {
	if len(pcm) == 0 {
		winAudioBuf.reset()
		return
	}
	startWinAudioLoop()
	winAudioBuf.push(pcm)
}

func defaultRenderEndpoint(devices *comObj) (*comObj, string, error) {
	// eRender=0, eConsole=0
	dev, err := devices.object("GetDefaultAudioEndpoint", 4, 0, 0)
	if err != nil {
		return nil, "", err
	}
	var id *uint16
	if err = dev.invoke("IMMDevice.GetId", 5, unsafe.Pointer(&id)); err != nil {
		dev.release()
		return nil, "", err
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(id)))
	return dev, windows.UTF16PtrToString(id), nil
}

func runWinWASAPIRenderLoop() {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return
	}
	for !winAudioClosed.Load() {
		if err := runWinWASAPISession(); err != nil && !winAudioClosed.Load() {
			log.Printf("[viewer/audio] WASAPI render error: %v (retrying in 2s)", err)
		}
		select {
		case <-winAudioStop:
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func runWinWASAPISession() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if err := checkHR("CoInitializeEx", hr); err != nil {
		return err
	}
	defer procCoUninitialize.Call()

	var devices *comObj
	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)),
		0,
		1,
		uintptr(unsafe.Pointer(&iidMMDeviceEnumerator)),
		uintptr(unsafe.Pointer(&devices)),
	)
	if err := checkHR("CoCreateInstance(MMDeviceEnumerator)", hr); err != nil {
		return err
	}
	defer devices.release()

	dev, devID, err := defaultRenderEndpoint(devices)
	if err != nil {
		return err
	}
	defer dev.release()

	client, err := dev.object("IMMDevice.Activate", 3, unsafe.Pointer(&iidAudioClient), 23, 0)
	if err != nil {
		return err
	}
	defer client.release()

	// WAVEFORMATEX: PCM16, 2ch, 48000Hz, 192000 bytes/sec, blockAlign=4, bits=16
	format := [9]uint16{1, 2, 48000, 0, 192000 & 0xffff, 192000 >> 16, 4, 16, 0}
	const flags = 0x80000000 | 0x08000000 // AUTOCONVERTPCM | SRC_DEFAULT_QUALITY
	// 60ms shared buffer
	if err = client.invoke("IAudioClient.Initialize", 3, 0, uint32(flags), int64(600000), int64(0), unsafe.Pointer(&format), 0); err != nil {
		return err
	}

	var bufFrames uint32
	if err = client.invoke("IAudioClient.GetBufferSize", 4, unsafe.Pointer(&bufFrames)); err != nil {
		return err
	}
	render, err := client.object("GetService(IAudioRenderClient)", 14, unsafe.Pointer(&iidAudioRenderClient))
	if err != nil {
		return err
	}
	defer render.release()

	if err = client.invoke("IAudioClient.Start", 10); err != nil {
		return err
	}
	defer client.call(11)

	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	checkDev := time.NewTicker(2 * time.Second)
	defer checkDev.Stop()

	tmp := make([]int16, int(bufFrames)*2)
	for {
		select {
		case <-winAudioStop:
			return nil
		case <-checkDev.C:
			cur, nextID, e := defaultRenderEndpoint(devices)
			if e != nil {
				return e
			}
			cur.release()
			if nextID != devID {
				return nil
			}
		case <-tick.C:
			var padding uint32
			if err = client.invoke("IAudioClient.GetCurrentPadding", 6, unsafe.Pointer(&padding)); err != nil {
				return err
			}
			if padding >= bufFrames {
				continue
			}
			avail := bufFrames - padding
			if avail == 0 {
				continue
			}
			want := int(avail) * 2
			if want > len(tmp) {
				tmp = make([]int16, want)
			}
			gotSamples := winAudioBuf.popInto(tmp[:want])
			gotFrames := uint32(gotSamples / 2)
			if gotFrames == 0 {
				continue
			}
			var ptr *byte
			if err = render.invoke("IAudioRenderClient.GetBuffer", 3, gotFrames, unsafe.Pointer(&ptr)); err != nil {
				return err
			}
			dst := unsafe.Slice((*int16)(unsafe.Pointer(ptr)), int(gotFrames)*2)
			copy(dst, tmp[:int(gotFrames)*2])
			if err = render.invoke("IAudioRenderClient.ReleaseBuffer", 4, gotFrames, uint32(0)); err != nil {
				return err
			}
			winAudioPlayed.Store(true)
		}
	}
}
