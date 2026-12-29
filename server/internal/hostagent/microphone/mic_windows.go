//go:build windows

package microphone

import (
	"context"
	"strings"
	"sync/atomic"
	"syscall"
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
	winMicRingCount = 5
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
	winMicOut     uintptr
	winMicRate    int
	winMicSlots   [winMicRingCount]winMicSlot
	winMicIdx     int
	winMicBlocked int
)

func findPreferredWinWaveOutDevice() uintptr {
	n, _, _ := procWaveOutGetNumDevs.Call()
	for i := uintptr(0); i < n; i++ {
		if isVirtualWaveOut(i) {
			return i
		}
	}
	return waveMapper
}

// WinMM truncates the endpoint label to 31 UTF-16 units. Exclude generic
// VB-Audio mixers and physical or renamed speakers without the cable prefix.
func isVirtualWaveOut(device uintptr) bool {
	var caps waveOutCapsW
	r, _, _ := procWaveOutGetDevCapsW.Call(device, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
	if r != 0 {
		return false
	}
	name := strings.ToLower(syscall.UTF16ToString(caps.szPname[:]))
	return strings.HasPrefix(name, "cable input (vb-audio virtual c") || strings.HasPrefix(name, "cable input (vb-audio cable")
}

func closeWinMicLocked() {
	if winMicOut == 0 {
		return
	}
	procWaveOutReset.Call(winMicOut)
	for i := range winMicSlots {
		if atomic.LoadUint32(&winMicSlots[i].hdr.dwFlags)&whdrPrepared != 0 {
			procWaveOutUnprepHdr.Call(winMicOut, uintptr(unsafe.Pointer(&winMicSlots[i].hdr)), unsafe.Sizeof(winMicSlots[i].hdr))
		}
		winMicSlots[i].hdr = waveHdr{}
		winMicSlots[i].buf = nil
	}
	procWaveOutClose.Call(winMicOut)
	winMicOut = 0
	winMicRate = 0
	winMicIdx = 0
	winMicBlocked = 0
}

type winVirtualMic struct{}

func (winVirtualMic) close() { closeWinMicLocked() }
func openVirtualMic(_ context.Context) micDevice {
	if !openWinMicLocked(micRate) {
		return nil
	}
	return winVirtualMic{}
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
	if devID == waveMapper {
		return false
	}
	var hOut uintptr
	r, _, _ := procWaveOutOpen.Call(
		uintptr(unsafe.Pointer(&hOut)),
		devID,
		uintptr(unsafe.Pointer(&wfx)),
		0,
		0,
		0,
	)
	if r != 0 || hOut == 0 {
		return false
	}
	if !isVirtualWaveOut(hOut) {
		procWaveOutClose.Call(hOut)
		return false
	}
	winMicOut = hOut
	winMicRate = sampleRate
	return true
}

func (winVirtualMic) write(pcm []byte) bool {
	if len(pcm) == 0 {
		return true
	}
	slot := &winMicSlots[winMicIdx%winMicRingCount]
	winMicIdx++

	if flags := atomic.LoadUint32(&slot.hdr.dwFlags); flags&whdrPrepared != 0 {
		if flags&whdrDone == 0 {
			// Buffer is still playing; drop this chunk to avoid blocking the control loop.
			winMicBlocked++
			return winMicBlocked < 25 // End after 500ms without a free slot.
		}
		if r, _, _ := procWaveOutUnprepHdr.Call(winMicOut, uintptr(unsafe.Pointer(&slot.hdr)), unsafe.Sizeof(slot.hdr)); r != 0 {
			return false
		}
	}
	winMicBlocked = 0
	slot.buf = append(slot.buf[:0], pcm...)
	slot.hdr = waveHdr{
		lpData:         uintptr(unsafe.Pointer(&slot.buf[0])),
		dwBufferLength: uint32(len(slot.buf)),
	}
	if r, _, _ := procWaveOutPrepareHdr.Call(winMicOut, uintptr(unsafe.Pointer(&slot.hdr)), unsafe.Sizeof(slot.hdr)); r != 0 {
		return false
	}
	r, _, _ := procWaveOutWrite.Call(winMicOut, uintptr(unsafe.Pointer(&slot.hdr)), unsafe.Sizeof(slot.hdr))
	return r == 0
}
