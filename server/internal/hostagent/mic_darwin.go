//go:build darwin

package hostagent

/*
#cgo LDFLAGS: -framework AudioToolbox -framework CoreAudio -framework CoreFoundation
#include <stdint.h>

int xdeskHostMicStart(int sampleRate);
void xdeskHostMicFeed(const uint8_t *pcm, int byteLen);
void xdeskHostMicStop(void);
*/
import "C"

import (
	"sync"
	"time"
	"unsafe"
)

var (
	macMicMu    sync.Mutex
	macMicRate  int
	macMicTimer *time.Timer
)

// FeedHostMicPCM plays mono PCM16 microphone audio received from the controller
// on the macOS host, preferring a BlackHole/VB-Cable virtual audio device when installed.
func FeedHostMicPCM(pcm []byte, sampleRate int) {
	if len(pcm) < 2 {
		return
	}
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	macMicMu.Lock()
	defer macMicMu.Unlock()

	if macMicRate != sampleRate {
		if macMicRate != 0 {
			C.xdeskHostMicStop()
		}
		if C.xdeskHostMicStart(C.int(sampleRate)) != 0 {
			macMicRate = 0
			return
		}
		macMicRate = sampleRate
	}
	C.xdeskHostMicFeed((*C.uint8_t)(unsafe.Pointer(&pcm[0])), C.int(len(pcm)))

	if macMicTimer != nil {
		macMicTimer.Stop()
	}
	macMicTimer = time.AfterFunc(4*time.Second, func() {
		StopHostMic()
	})
}

// StopHostMic stops and releases the macOS AudioQueue playback resources.
func StopHostMic() {
	macMicMu.Lock()
	defer macMicMu.Unlock()
	if macMicTimer != nil {
		macMicTimer.Stop()
		macMicTimer = nil
	}
	if macMicRate != 0 {
		C.xdeskHostMicStop()
		macMicRate = 0
	}
}
