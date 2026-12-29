//go:build windows

package audio

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/wincom"
)

var (
	// WASAPI GUIDs
	clsidMMDeviceEnumerator = wincom.GUID{Data1: 0xbcde0395, Data2: 0xe52f, Data3: 0x467c, Data4: [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	iidMMDeviceEnumerator   = wincom.GUID{Data1: 0xa95664d2, Data2: 0x9614, Data3: 0x4f35, Data4: [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	iidAudioClient          = wincom.GUID{Data1: 0x1cb9ad4c, Data2: 0xdbfa, Data3: 0x4c32, Data4: [8]byte{0xb1, 0x78, 0xc2, 0xf5, 0x68, 0xa7, 0x03, 0xb2}}
	iidAudioRenderClient    = wincom.GUID{Data1: 0xf294acfc, Data2: 0x3146, Data3: 0x4483, Data4: [8]byte{0xa7, 0xbf, 0xad, 0xdc, 0xa7, 0xc2, 0x60, 0xe2}}
)

var (
	winAudioOnce sync.Once
	// ~120ms @ 48kHz stereo = 48000 * 2 * 0.12 = 11520 int16 samples.
	winAudioBuf             = newPCMRing(11520)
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

func StopOutput() {
	winAudioMu.Lock()
	defer winAudioMu.Unlock()
	winAudioClosed = true
	if winAudioStop != 0 {
		_ = windows.SetEvent(winAudioStop)
	}
}

func PlayPCM(pcm []int16) {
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

func defaultRenderEndpoint(devices *wincom.Object) (*wincom.Object, string, error) {
	// eRender=0, eConsole=0
	dev, err := devices.GetObject("GetDefaultAudioEndpoint", 4, 0, 0)
	if err != nil {
		return nil, "", err
	}
	var id *uint16
	if err = dev.Invoke("IMMDevice.GetId", 5, unsafe.Pointer(&id)); err != nil {
		dev.Release()
		return nil, "", err
	}
	defer wincom.Free(unsafe.Pointer(id))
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

func callWinAudio(client *wincom.Object, method string, slot int, args ...any) error {
	hr := client.Call(slot, args...)
	if uint32(hr) == 0x88890004 { // AUDCLNT_E_DEVICE_INVALIDATED
		return errAudioEndpointInvalid
	}
	return wincom.CheckHR(method, hr)
}

func runWinWASAPISession(stop, wake windows.Handle) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if err := wincom.Initialize(); err != nil {
		return err
	}
	defer wincom.Uninitialize.Call()

	devices, err := wincom.CreateInProc("CoCreateInstance(MMDeviceEnumerator)", &clsidMMDeviceEnumerator, &iidMMDeviceEnumerator)
	if err != nil {
		return err
	}
	defer devices.Release()

	dev, devID, err := defaultRenderEndpoint(devices)
	if err != nil {
		return err
	}
	defer dev.Release()

	// Release the audio client before closing its event handle.
	ready, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(ready)
	client, err := dev.GetObject("IMMDevice.Activate", 3, unsafe.Pointer(&iidAudioClient), 23, 0)
	if err != nil {
		return err
	}
	defer client.Release()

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
	if err = client.Invoke("IAudioClient.GetBufferSize", 4, unsafe.Pointer(&bufFrames)); err != nil {
		return err
	}
	render, err := client.GetObject("GetService(IAudioRenderClient)", 14, unsafe.Pointer(&iidAudioRenderClient))
	if err != nil {
		return err
	}
	defer render.Release()

	started := false
	defer func() {
		if started {
			client.Call(11)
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
			cur.Release()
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
	}
}
