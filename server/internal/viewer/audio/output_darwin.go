//go:build darwin && cgo

package audio

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework AudioToolbox -framework Foundation
#include "output_darwin.h"
*/
import "C"

import "unsafe"

func PlayPCM(pcm []int16) {
	if len(pcm) == 0 {
		C.xdesk_viewer_pcm(nil, 0)
		return
	}
	C.xdesk_viewer_pcm((*C.int16_t)(unsafe.Pointer(&pcm[0])), C.int(len(pcm)/2))
}
