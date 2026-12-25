package hostagent

import (
	"context"
	"fmt"
	"log"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	coCreateInstance        = ole32DLL.NewProc("CoCreateInstance")
	clsidMMDeviceEnumerator = guid{0xbcde0395, 0xe52f, 0x467c, [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	iidMMDeviceEnumerator   = guid{0xa95664d2, 0x9614, 0x4f35, [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	iidAudioClient          = guid{0x1cb9ad4c, 0xdbfa, 0x4c32, [8]byte{0xb1, 0x78, 0xc2, 0xf5, 0x68, 0xa7, 0x03, 0xb2}}
	iidAudioCaptureClient   = guid{0xc8adbd64, 0xe71e, 0x48a0, [8]byte{0xa4, 0xde, 0x18, 0x5c, 0x39, 0x5c, 0xd3, 0x17}}
)

func mutedAudio(track SampleWriter) bool {
	w, ok := track.(sessionAudioWriter)
	return ok && w.ps.audioMuted.Load()
}

// StartAudioCapture never opens a microphone or starts an external process.
func StartAudioCapture(ctx context.Context, track SampleWriter) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		log.Print("[audio] WASAPI requires 64-bit host")
		return
	}
	for ctx.Err() == nil {
		delay := 200 * time.Millisecond
		if !mutedAudio(track) {
			if err := loopback(ctx, track); err != nil && ctx.Err() == nil {
				markAudioError(track, true)
				log.Printf("[audio] WASAPI: %v; retrying in 3s", err)
				delay = 3 * time.Second
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func defaultRender(devices *comObj) (*comObj, string, error) {
	// eRender, eConsole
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

func loopback(ctx context.Context, track SampleWriter) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if err := checkHR("CoInitializeEx", hr); err != nil {
		return err
	}
	defer procCoUninitialize.Call()
	var devices *comObj
	hr, _, _ = coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, 1, uintptr(unsafe.Pointer(&iidMMDeviceEnumerator)), uintptr(unsafe.Pointer(&devices)))
	if err := checkHR("CoCreateInstance(MMDeviceEnumerator)", hr); err != nil {
		return err
	}
	defer devices.release()
	dev, id, err := defaultRender(devices)
	if err != nil {
		return err
	}
	defer dev.release()
	client, err := dev.object("IMMDevice.Activate", 3, unsafe.Pointer(&iidAudioClient), 23, 0)
	if err != nil {
		return err
	}
	defer client.release()
	// WAVEFORMATEX (PCM16). Let the shared audio engine handle the endpoint's
	// native sample rate, channel count and floating point conversion.
	format := [9]uint16{1, 2, 48000, 0, 192000 & 0xffff, 192000 >> 16, 4, 16, 0}
	const flags = 0x00020000 | 0x80000000 | 0x08000000 // LOOPBACK | AUTOCONVERTPCM | SRC_DEFAULT_QUALITY
	if err = client.invoke("IAudioClient.Initialize", 3, 0, uint32(flags), int64(1000000), int64(0), unsafe.Pointer(&format), 0); err != nil {
		return err
	}
	capture, err := client.object("GetService(IAudioCaptureClient)", 14, unsafe.Pointer(&iidAudioCaptureClient))
	if err != nil {
		return err
	}
	defer capture.release()
	p, err := newOpusPacketizer()
	if err != nil {
		return err
	}
	if err = client.invoke("IAudioClient.Start", 10); err != nil {
		return err
	}
	defer client.call(11)
	markAudioError(track, false)
	log.Print("[audio] WASAPI loopback started: 48 kHz stereo Opus, 20 ms")
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	check := time.NewTicker(2 * time.Second)
	defer check.Stop()
	var pcm []byte
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-check.C:
			current, next, e := defaultRender(devices)
			if e != nil {
				return e
			}
			current.release()
			if next != id {
				log.Print("[audio] default playback device changed")
				return nil
			}
		case <-poll.C:
			for ctx.Err() == nil {
				if mutedAudio(track) {
					return nil
				}
				var data *byte
				var frames, status uint32
				hr = capture.call(3, unsafe.Pointer(&data), unsafe.Pointer(&frames), unsafe.Pointer(&status), 0, 0)
				if uint32(hr) == 0x08890001 {
					break
				} // AUDCLNT_S_BUFFER_EMPTY
				if err = checkHR("IAudioCaptureClient.GetBuffer", hr); err != nil {
					return err
				}
				if frames == 0 {
					break
				}
				if frames > 48000 || (data == nil && status&2 == 0) {
					capture.call(4, frames)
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
				if err = capture.invoke("ReleaseBuffer", 4, frames); err != nil {
					return err
				}
				if status&1 != 0 {
					p.used = 0
				} // discontinuity
				if err = p.push(pcm, track); err != nil {
					return err
				}
			}
		}
	}
}

// IAudioEndpointVolume. Reopen the original endpoint by ID on disconnect.
func endpointMute(id string, mute bool) (string, bool, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if err := checkHR("CoInitializeEx", hr); err != nil {
		return "", false, err
	}
	defer procCoUninitialize.Call()
	var devices *comObj
	hr, _, _ = coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, 1, uintptr(unsafe.Pointer(&iidMMDeviceEnumerator)), uintptr(unsafe.Pointer(&devices)))
	if err := checkHR("MMDeviceEnumerator", hr); err != nil {
		return "", false, err
	}
	defer devices.release()
	var dev *comObj
	var err error
	if id == "" {
		dev, id, err = defaultRender(devices)
	} else {
		ptr, e := windows.UTF16PtrFromString(id)
		if e != nil {
			return "", false, e
		}
		dev, err = devices.object("GetDevice", 5, unsafe.Pointer(ptr))
	}
	if err != nil {
		return "", false, err
	}
	defer dev.release()
	iid := guid{0x5cdf2c82, 0x841e, 0x4546, [8]byte{0x97, 0x22, 0x0c, 0xf7, 0x40, 0x78, 0x22, 0x9a}}
	vol, err := dev.object("IAudioEndpointVolume", 3, unsafe.Pointer(&iid), 23, 0)
	if err != nil {
		return "", false, err
	}
	defer vol.release()
	var state int32
	if err = vol.invoke("GetMute", 15, unsafe.Pointer(&state)); err != nil {
		return "", false, err
	}
	if (state != 0) == mute {
		return id, false, nil
	}
	flag := 0
	if mute {
		if err := recordPrivacyUndo(privacyUndo{Kind: "windows-audio", Target: id}); err != nil {
			return id, false, err
		}
		flag = 1
	}
	err = vol.invoke("SetMute", 14, flag, 0)
	if mute && err != nil {
		var actualState int32
		if readErr := vol.invoke("GetMute", 15, unsafe.Pointer(&actualState)); readErr == nil && actualState == 0 {
			clearPrivacyUndo(privacyUndo{Kind: "windows-audio", Target: id})
		}
	}
	return id, err == nil, err
}
func muteOutput() (restoreMute, error) {
	id, changed, err := endpointMute("", true)
	if !changed {
		return nil, err
	}
	return func() error {
		if err := restoreWindowsPrivacyAudio(id); err != nil {
			return err
		}
		clearPrivacyUndo(privacyUndo{Kind: "windows-audio", Target: id})
		return nil
	}, nil
}
