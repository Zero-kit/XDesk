//go:build windows

package hostagent

import (
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	winmmDLL               = syscall.NewLazyDLL("winmm.dll")
	procWaveOutGetNumDevs  = winmmDLL.NewProc("waveOutGetNumDevs")
	procWaveOutGetDevCapsW = winmmDLL.NewProc("waveOutGetDevCapsW")
	procWaveOutOpen        = winmmDLL.NewProc("waveOutOpen")
	procWaveOutPrepareHdr  = winmmDLL.NewProc("waveOutPrepareHeader")
	procWaveOutWrite       = winmmDLL.NewProc("waveOutWrite")
	procWaveOutUnprepHdr   = winmmDLL.NewProc("waveOutUnprepareHeader")
	procWaveOutReset       = winmmDLL.NewProc("waveOutReset")
	procWaveOutClose       = winmmDLL.NewProc("waveOutClose")
)

const (
	waveFormatPCM   = 1
	waveMapper      = 0xFFFFFFFF
	whdrDone        = 0x00000001
	whdrPrepared    = 0x00000002
	winMicRingCount = 12
)

type waveFormatEx struct {
	wFormatTag      uint16
	nChannels       uint16
	nSamplesPerSec  uint32
	nAvgBytesPerSec uint32
	nBlockAlign     uint16
	wBitsPerSample  uint16
	cbSize          uint16
}

type waveHdr struct {
	lpData          uintptr
	dwBufferLength  uint32
	dwBytesRecorded uint32
	dwUser          uintptr
	dwFlags         uint32
	dwLoops         uint32
	lpNext          uintptr
	reserved        uintptr
}

type waveOutCapsW struct {
	wMid           uint16
	wPid           uint16
	vDriverVersion uint32
	szPname        [32]uint16
	dwFormats      uint32
	wChannels      uint16
	wReserved1     uint16
	dwSupport      uint32
}

type winMicSlot struct {
	hdr waveHdr
	buf []byte
}

var (
	winMicMu    sync.Mutex
	winMicOut   uintptr
	winMicRate  int
	winMicSlots [winMicRingCount]winMicSlot
	winMicIdx   int
	winMicTimer *time.Timer
)

func findPreferredWinWaveOutDevice() uintptr {
	n, _, _ := procWaveOutGetNumDevs.Call()
	for i := uintptr(0); i < n; i++ {
		var caps waveOutCapsW
		r, _, _ := procWaveOutGetDevCapsW.Call(i, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if r != 0 {
			continue
		}
		name := strings.ToLower(syscall.UTF16ToString(caps.szPname[:]))
		if strings.Contains(name, "cable input") || strings.Contains(name, "vb-audio") || strings.Contains(name, "virtual") {
			return i
		}
	}
	return waveMapper
}

func closeWinMicLocked() {
	if winMicOut == 0 {
		return
	}
	procWaveOutReset.Call(winMicOut)
	for i := range winMicSlots {
		if winMicSlots[i].hdr.dwFlags&whdrPrepared != 0 {
			procWaveOutUnprepHdr.Call(winMicOut, uintptr(unsafe.Pointer(&winMicSlots[i].hdr)), unsafe.Sizeof(winMicSlots[i].hdr))
		}
		winMicSlots[i].hdr = waveHdr{}
		winMicSlots[i].buf = nil
	}
	procWaveOutClose.Call(winMicOut)
	winMicOut = 0
	winMicRate = 0
	winMicIdx = 0
}

func openWinMicLocked(sampleRate int) bool {
	if winMicOut != 0 && winMicRate == sampleRate {
		return true
	}
	closeWinMicLocked()
	wfx := waveFormatEx{
		wFormatTag:      waveFormatPCM,
		nChannels:       1,
		nSamplesPerSec:  uint32(sampleRate),
		nAvgBytesPerSec: uint32(sampleRate * 2),
		nBlockAlign:     2,
		wBitsPerSample:  16,
		cbSize:          0,
	}
	devID := findPreferredWinWaveOutDevice()
	var hOut uintptr
	r, _, _ := procWaveOutOpen.Call(
		uintptr(unsafe.Pointer(&hOut)),
		devID,
		uintptr(unsafe.Pointer(&wfx)),
		0,
		0,
		0,
	)
	if r != 0 && devID != waveMapper {
		r, _, _ = procWaveOutOpen.Call(
			uintptr(unsafe.Pointer(&hOut)),
			waveMapper,
			uintptr(unsafe.Pointer(&wfx)),
			0,
			0,
			0,
		)
	}
	if r != 0 || hOut == 0 {
		return false
	}
	winMicOut = hOut
	winMicRate = sampleRate
	return true
}

// FeedHostMicPCM plays mono PCM16 microphone audio on Windows, preferring a
// VB-Audio CABLE Input virtual device when installed and falling back to default output.
func FeedHostMicPCM(pcm []byte, sampleRate int) {
	if len(pcm) < 2 {
		return
	}
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	winMicMu.Lock()
	defer winMicMu.Unlock()

	if !openWinMicLocked(sampleRate) {
		return
	}

	slot := &winMicSlots[winMicIdx%winMicRingCount]
	winMicIdx++

	if slot.hdr.dwFlags&whdrPrepared != 0 {
		if slot.hdr.dwFlags&whdrDone == 0 {
			// Buffer is still playing; drop this chunk to avoid blocking the control loop.
			return
		}
		procWaveOutUnprepHdr.Call(winMicOut, uintptr(unsafe.Pointer(&slot.hdr)), unsafe.Sizeof(slot.hdr))
	}

	slot.buf = append(slot.buf[:0], pcm...)
	slot.hdr = waveHdr{
		lpData:         uintptr(unsafe.Pointer(&slot.buf[0])),
		dwBufferLength: uint32(len(slot.buf)),
	}
	if r, _, _ := procWaveOutPrepareHdr.Call(winMicOut, uintptr(unsafe.Pointer(&slot.hdr)), unsafe.Sizeof(slot.hdr)); r != 0 {
		return
	}
	procWaveOutWrite.Call(winMicOut, uintptr(unsafe.Pointer(&slot.hdr)), unsafe.Sizeof(slot.hdr))

	if winMicTimer != nil {
		winMicTimer.Stop()
	}
	winMicTimer = time.AfterFunc(4*time.Second, func() {
		StopHostMic()
	})
}

// StopHostMic closes the Windows waveOut microphone playback handle.
func StopHostMic() {
	winMicMu.Lock()
	defer winMicMu.Unlock()
	if winMicTimer != nil {
		winMicTimer.Stop()
		winMicTimer = nil
	}
	closeWinMicLocked()
}
