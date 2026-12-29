package hostagent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	audioenc "xdesk/server/internal/hostagent/audio"
	"xdesk/server/internal/hostagent/retry"
	"xdesk/server/internal/wincom"
)

var (
	iidAudioClient        = windows.GUID{Data1: 0x1cb9ad4c, Data2: 0xdbfa, Data3: 0x4c32, Data4: [8]byte{0xb1, 0x78, 0xc2, 0xf5, 0x68, 0xa7, 0x03, 0xb2}}
	iidAudioCaptureClient = windows.GUID{Data1: 0xc8adbd64, Data2: 0xe71e, Data3: 0x48a0, Data4: [8]byte{0xa4, 0xde, 0x18, 0x5c, 0x39, 0x5c, 0xd3, 0x17}}
)

func mutedAudio(track SampleWriter) bool {
	w, ok := track.(sessionAudioWriter)
	return ok && w.ps.audioMuted.Load()
}

var (
	errPlaybackDeviceChanged = errors.New("default playback device changed")
	errPlaybackInvalidated   = errors.New("playback device invalidated")
)

// StartAudioCapture never opens a microphone or starts an external process.
func StartAudioCapture(ctx context.Context, track SampleWriter) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		log.Print("[audio] WASAPI requires 64-bit host")
		return
	}
	// Older Windows releases did not signal event-driven loopback streams.
	eventDriven := windows.RtlGetVersion().BuildNumber >= 15063
	var lastInvalidation time.Time
	for ctx.Err() == nil {
		if mutedAudio(track) {
			// runAudio owns audioChange and cancels this child before it
			// starts capture again. Two receivers can lose the wakeup.
			<-ctx.Done()
			return
		}
		err := loopback(ctx, track, eventDriven)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			continue
		}
		if errors.Is(err, errPlaybackDeviceChanged) {
			log.Printf("[audio] %v", err)
			continue
		}
		if errors.Is(err, errPlaybackInvalidated) && time.Since(lastInvalidation) >= 3*time.Second {
			lastInvalidation = time.Now()
			continue
		}
		markAudioError(track, true)
		log.Printf("[audio] WASAPI: %v; retrying in 3s", err)
		if !retry.Wait(ctx, 3*time.Second) {
			return
		}
	}
}

func checkLoopbackHR(method string, hr uintptr) error {
	if uint32(hr) == 0x88890004 { // AUDCLNT_E_DEVICE_INVALIDATED
		return errPlaybackInvalidated
	}
	return wincom.CheckHR(method, hr)
}

func loopback(ctx context.Context, track SampleWriter, eventDriven bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := wincom.InitializeEx.Call(0, 0)
	if err := wincom.CheckHR("CoInitializeEx", hr); err != nil {
		return err
	}
	defer wincom.Uninitialize.Call()
	var devices *wincom.Object
	hr, _, _ = wincom.CreateInstance.Call(uintptr(unsafe.Pointer(&audioenc.RenderEnumeratorClass)), 0, 1, uintptr(unsafe.Pointer(&audioenc.RenderEnumeratorIID)), uintptr(unsafe.Pointer(&devices)))
	if err := wincom.CheckHR("CoCreateInstance(MMDeviceEnumerator)", hr); err != nil {
		return err
	}
	defer devices.Release()
	dev, id, err := audioenc.DefaultRender(devices)
	if err != nil {
		return err
	}
	defer dev.Release()
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(stop)
	signaled := make(chan struct{})
	unregister := context.AfterFunc(ctx, func() {
		defer close(signaled)
		_ = windows.SetEvent(stop)
	})
	defer func() {
		if !unregister() {
			<-signaled
		}
	}()
	events := []windows.Handle{stop}
	var ready windows.Handle
	if eventDriven {
		ready, err = windows.CreateEvent(nil, 0, 0, nil)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(ready)
		events = append(events, ready)
	}

	client, err := dev.GetObject("IMMDevice.Activate", 3, unsafe.Pointer(&iidAudioClient), 23, 0)
	if err != nil {
		return err
	}
	defer client.Release()
	// WAVEFORMATEX (PCM16). Let the shared audio engine handle the endpoint's
	// native sample rate, channel count and floating point conversion.
	format := [9]uint16{1, 2, 48000, 0, 192000 & 0xffff, 192000 >> 16, 4, 16, 0}
	flags := uint32(0x00020000 | 0x80000000 | 0x08000000) // LOOPBACK | AUTOCONVERTPCM | SRC_DEFAULT_QUALITY
	bufferDuration := int64(1000000)
	if eventDriven {
		flags |= 0x00040000 // EVENTCALLBACK
		bufferDuration = 0
	}
	hr = client.Call(3, 0, flags, bufferDuration, int64(0), unsafe.Pointer(&format), 0)
	if err := checkLoopbackHR("IAudioClient.Initialize", hr); err != nil {
		return err
	}
	if eventDriven {
		if err := checkLoopbackHR("IAudioClient.SetEventHandle", client.Call(13, uintptr(ready))); err != nil {
			return err
		}
	}
	capture, err := client.GetObject("GetService(IAudioCaptureClient)", 14, unsafe.Pointer(&iidAudioCaptureClient))
	if err != nil {
		return err
	}
	defer capture.Release()
	p, err := audioenc.NewPacketizer()
	if err != nil {
		return err
	}
	if err := checkLoopbackHR("IAudioClient.Start", client.Call(10)); err != nil {
		return err
	}
	defer client.Call(11)
	markAudioError(track, false)
	log.Print("[audio] WASAPI loopback started: 48 kHz stereo Opus, 20 ms")
	const checkInterval = 500 * time.Millisecond
	nextCheck := time.Now().Add(checkInterval)
	var pcm []byte
	for ctx.Err() == nil && !mutedAudio(track) {
		delay := max(time.Duration(0), time.Until(nextCheck))
		if !eventDriven {
			delay = min(delay, 10*time.Millisecond)
		}
		waitMS := uint32((delay + time.Millisecond - 1) / time.Millisecond)
		event, err := windows.WaitForMultipleObjects(events, false, waitMS)
		if err != nil {
			return err
		}
		if event == windows.WAIT_OBJECT_0 || ctx.Err() != nil || mutedAudio(track) {
			return nil
		}
		if !time.Now().Before(nextCheck) {
			current, next, err := audioenc.DefaultRender(devices)
			if err != nil {
				return err
			}
			current.Release()
			if next != id {
				return errPlaybackDeviceChanged
			}
			nextCheck = time.Now().Add(checkInterval)
		}
		if eventDriven && event == uint32(windows.WAIT_TIMEOUT) {
			continue
		}
		for ctx.Err() == nil {
			if mutedAudio(track) {
				return nil
			}
			var data *byte
			var frames, status uint32
			hr = capture.Call(3, unsafe.Pointer(&data), unsafe.Pointer(&frames), unsafe.Pointer(&status), 0, 0)
			if uint32(hr) == 0x08890001 {
				break
			} // AUDCLNT_S_BUFFER_EMPTY
			if err = checkLoopbackHR("IAudioCaptureClient.GetBuffer", hr); err != nil {
				return err
			}
			if frames == 0 {
				break
			}
			if frames > 48000 || (data == nil && status&2 == 0) {
				capture.Call(4, frames)
				return fmt.Errorf("invalid WASAPI packet (%d frames)", frames)
			}
			n := int(frames) * 4
			if cap(pcm) < n {
				pcm = make([]byte, n)
			}
			pcm = pcm[:n]
			if status&2 != 0 {
				clear(pcm)
			} else {
				copy(pcm, unsafe.Slice(data, n))
			}
			// Return endpoint memory before encoding or writing to the network.
			if err = checkLoopbackHR("IAudioCaptureClient.ReleaseBuffer", capture.Call(4, frames)); err != nil {
				return err
			}
			if status&1 != 0 {
				p.DiscardPartial()
			} // discontinuity
			if err = p.Push(pcm, track); err != nil {
				return err
			}
		}
	}
	return nil
}
