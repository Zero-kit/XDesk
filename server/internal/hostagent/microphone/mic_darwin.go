//go:build darwin && cgo

package microphone

/*
#cgo LDFLAGS: -framework AudioToolbox -framework CoreAudio -framework CoreFoundation
#include <stdint.h>

int xdeskHostMicStart(int sampleRate);
int xdeskHostMicFeed(const uint8_t *pcm, int byteLen);
void xdeskHostMicStop(void);
*/
import "C"

import (
	"context"
	"unsafe"
)

type macVirtualMic struct{}

func openVirtualMic(_ context.Context) micDevice {
	if C.xdeskHostMicStart(micRate) != 0 {
		return nil
	}
	return macVirtualMic{}
}
func (macVirtualMic) write(pcm []byte) bool {
	if len(pcm) == 0 {
		return true
	}
	return C.xdeskHostMicFeed((*C.uint8_t)(unsafe.Pointer(&pcm[0])), C.int(len(pcm))) == 0
}
func (macVirtualMic) close() { C.xdeskHostMicStop() }
