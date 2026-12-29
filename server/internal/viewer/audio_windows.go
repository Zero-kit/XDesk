//go:build windows

package viewer

import (
	"errors"
	"fmt"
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
	// ~120ms @ 48kHz stereo = 48000 * 2 * 0.12 = 11520 int16 samples.
	winAudioBuf             = newWinAudioRing(11520)
	winAudioPlayed          atomic.Bool
	winAudioMu              sync.Mutex
	winAudioStop            windows.Handle
	winAudioWake            windows.Handle
	winAudioClosed          bool
	errAudioEndpointChanged = errors.New("default audio endpoint changed")
	errAudioEndpointInvalid = errors.New("audio endpoint invalidated")
)

func startWinAudioLoop() {
	winAudioOnce.Do(func() {
		if unsafe.Sizeof(uintptr(0)) != 8 {
			return
		}
		winAudioMu.Lock()
		defer winAudioMu.Unlock()
		if winAudioClosed {
			return
		}
		stop, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			log.Printf("[viewer/audio] create stop event: %v", err)
			return
		}
		wake, err := windows.CreateEvent(nil, 0, 0, nil)
		if err != nil {
			windows.CloseHandle(stop)
			log.Printf("[viewer/audio] create PCM event: %v", err)
			return
		}
		winAudioStop, winAudioWake = stop, wake
		go runWinWASAPIRenderLoop(stop, wake)
	})
}

func stopWinAudioLoop() {
	winAudioMu.Lock()
	defer winAudioMu.Unlock()
	winAudioClosed = true
	if winAudioStop != 0 {
		_ = windows.SetEvent(winAudioStop)
	}
}

func PlayNativePCM(pcm []int16) {
	if len(pcm) == 0 {
		winAudioBuf.reset()
		return
	}
	startWinAudioLoop()
	winAudioBuf.push(pcm)
	winAudioMu.Lock()
	if winAudioWake != 0 {
		_ = windows.SetEvent(winAudioWake)
	}
	winAudioMu.Unlock()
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

func runWinWASAPIRenderLoop(stop, wake windows.Handle) {
	defer func() {
		winAudioMu.Lock()
		defer winAudioMu.Unlock()
		winAudioStop, winAudioWake = 0, 0
		windows.CloseHandle(stop)
		windows.CloseHandle(wake)
	}()
	var lastRetry time.Time
	for {
		err := runWinWASAPISession(stop, wake)
		if err == nil {
			return
		}
		if errors.Is(err, errAudioEndpointChanged) {
			continue
		}
		if errors.Is(err, errAudioEndpointInvalid) && time.Since(lastRetry) >= 2*time.Second {
			lastRetry = time.Now()
			continue
		}
		log.Printf("[viewer/audio] WASAPI render error: %v (retrying in 2s)", err)
		event, waitErr := windows.WaitForSingleObject(stop, 2000)
		if waitErr != nil || event == windows.WAIT_OBJECT_0 {
			return
		}
	}
}

func callWinAudio(client *comObj, method string, slot int, args ...any) error {
	hr := client.call(slot, args...)
	if uint32(hr) == 0x88890004 { // AUDCLNT_E_DEVICE_INVALIDATED
		return errAudioEndpointInvalid
	}
	return checkHR(method, hr)
}

func runWinWASAPISession(stop, wake windows.Handle) error {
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

	// Release the audio client before closing its event handle.
	ready, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(ready)
	client, err := dev.object("IMMDevice.Activate", 3, unsafe.Pointer(&iidAudioClient), 23, 0)
	if err != nil {
		return err
	}
	defer client.release()

	// WAVEFORMATEX: PCM16, 2ch, 48000Hz, 192000 bytes/sec, blockAlign=4, bits=16
	format := [9]uint16{1, 2, 48000, 0, 192000 & 0xffff, 192000 >> 16, 4, 16, 0}
	const flags = 0x80000000 | 0x08000000 | 0x00040000 // AUTOCONVERTPCM | SRC_DEFAULT_QUALITY | EVENTCALLBACK
	if err = callWinAudio(client, "IAudioClient.Initialize", 3, 0, uint32(flags), int64(0), int64(0), unsafe.Pointer(&format), 0); err != nil {
		return err
	}
	if err = callWinAudio(client, "IAudioClient.SetEventHandle", 13, uintptr(ready)); err != nil {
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

	started := false
	defer func() {
		if started {
			client.call(11)
		}
	}()
	const checkInterval = 500 * time.Millisecond
	nextCheck := time.Now().Add(checkInterval)
	lastPCM := time.Now()
	tmp := make([]int16, int(bufFrames)*2)
	handles := []windows.Handle{stop, wake, ready}
	// An endpoint rebuild can inherit buffered PCM with its wake event already consumed.
	_ = windows.SetEvent(wake)
	for {
		timeout := uint32(windows.INFINITE)
		waitHandles := handles[:2]
		if started {
			waitHandles = handles
			remaining := time.Until(nextCheck)
			timeout = 0
			if remaining > 0 {
				timeout = uint32((remaining + time.Millisecond - 1) / time.Millisecond)
			}
		}
		event, err := windows.WaitForMultipleObjects(waitHandles, false, timeout)
		if err != nil {
			return err
		}
		switch event {
		case windows.WAIT_OBJECT_0:
			return nil
		case windows.WAIT_OBJECT_0 + 1, windows.WAIT_OBJECT_0 + 2, uint32(windows.WAIT_TIMEOUT):
		default:
			return fmt.Errorf("unexpected WASAPI wait result: %d", event)
		}
		if !time.Now().Before(nextCheck) {
			cur, nextID, err := defaultRenderEndpoint(devices)
			if err != nil {
				return err
			}
			cur.release()
			if nextID != devID {
				return errAudioEndpointChanged
			}
			nextCheck = time.Now().Add(checkInterval)
		}
		var padding uint32
		if err := callWinAudio(client, "IAudioClient.GetCurrentPadding", 6, unsafe.Pointer(&padding)); err != nil {
			return err
		}
		if padding >= bufFrames {
			continue
		}
		gotSamples := winAudioBuf.popInto(tmp[:int(bufFrames-padding)*2])
		gotFrames := uint32(gotSamples / 2)
		if gotFrames == 0 {
			if started && padding == 0 && time.Since(lastPCM) >= 80*time.Millisecond {
				if err := callWinAudio(client, "IAudioClient.Stop", 11); err != nil {
					return err
				}
				started = false
				_ = windows.ResetEvent(ready)
			}
			continue
		}
		var ptr *byte
		if err := callWinAudio(render, "IAudioRenderClient.GetBuffer", 3, gotFrames, unsafe.Pointer(&ptr)); err != nil {
			return err
		}
		dst := unsafe.Slice((*int16)(unsafe.Pointer(ptr)), int(gotFrames)*2)
		copy(dst, tmp[:int(gotFrames)*2])
		if err := callWinAudio(render, "IAudioRenderClient.ReleaseBuffer", 4, gotFrames, uint32(0)); err != nil {
			return err
		}
		if !started {
			if err := callWinAudio(client, "IAudioClient.Start", 10); err != nil {
				return err
			}
			started = true
		}
		lastPCM = time.Now()
		winAudioPlayed.Store(true)
	}
}
