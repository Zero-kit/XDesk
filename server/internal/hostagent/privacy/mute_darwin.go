//go:build darwin && cgo

package privacy

/*
#cgo LDFLAGS: -framework CoreAudio -framework CoreFoundation
#include <CoreAudio/CoreAudio.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>

static OSStatus outputUID(char *buf, int size) {
    AudioObjectPropertyAddress addr = { kAudioHardwarePropertyDefaultOutputDevice,
        kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain };
    AudioDeviceID device = kAudioObjectUnknown;
    UInt32 n = sizeof(device);
    OSStatus status = AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, NULL, &n, &device);
    if (status) return status;
    addr.mSelector = kAudioDevicePropertyDeviceUID;
    CFStringRef uid = NULL;
    n = sizeof(uid);
    status = AudioObjectGetPropertyData(device, &addr, 0, NULL, &n, &uid);
    if (status || !uid) return status ? status : kAudioHardwareBadDeviceError;
    Boolean ok = CFStringGetCString(uid, buf, size, kCFStringEncodingUTF8);
    CFRelease(uid);
    return ok ? noErr : kAudioHardwareBadPropertySizeError;
}

// Re-resolve the exact output in the recovery process, even after a route change.
static OSStatus outputMute(const char *key, int set, UInt32 *value) {
    AudioObjectPropertyAddress addr = { kAudioHardwarePropertyTranslateUIDToDevice,
        kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain };
    AudioDeviceID device = kAudioObjectUnknown;
    UInt32 n = sizeof(device);
    CFStringRef uid = CFStringCreateWithCString(NULL, key, kCFStringEncodingUTF8);
    if (!uid) return kAudioHardwareBadDeviceError;
    OSStatus status = AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, sizeof(uid), &uid, &n, &device);
    CFRelease(uid);
    if (status || device == kAudioObjectUnknown) return status ? status : kAudioHardwareBadDeviceError;
    addr.mSelector = kAudioDevicePropertyMute;
    addr.mScope = kAudioDevicePropertyScopeOutput;
    Boolean writable = false;
    status = AudioObjectIsPropertySettable(device, &addr, &writable);
    if (status || !writable) return kAudioHardwareUnknownPropertyError;
    n = sizeof(*value);
    if (set) return AudioObjectSetPropertyData(device, &addr, 0, NULL, n, value);
    return AudioObjectGetPropertyData(device, &addr, 0, NULL, &n, value);
}
*/
import "C"

import (
	"fmt"
	"strconv"
	"unsafe"
)

func defaultOutputUID() (string, error) {
	var uid [1024]C.char
	if status := C.outputUID(&uid[0], C.int(len(uid))); status != 0 {
		return "", fmt.Errorf("CoreAudio output: %d", status)
	}
	return C.GoString(&uid[0]), nil
}

func deviceMute(uid string, set bool, muted bool) (bool, error) {
	key := C.CString(uid)
	defer C.free(unsafe.Pointer(key))
	var value C.UInt32
	if muted {
		value = 1
	}
	var write C.int
	if set {
		write = 1
	}
	if status := C.outputMute(key, write, &value); status != 0 {
		return false, fmt.Errorf("CoreAudio mute: %d", status)
	}
	return value != 0, nil
}

func setMacMute(undo privacyUndo, on bool) error {
	if undo.Kind == "coreaudio" {
		_, err := deviceMute(undo.Target, true, on)
		return err
	}
	// The scripting fallback can address only the current default output.
	if undo.Target != "" {
		current, err := defaultOutputUID()
		if err != nil {
			return err
		}
		if current != undo.Target {
			return fmt.Errorf("default output changed")
		}
	}
	_, err := audioCommand("osascript", "-e", "set volume output muted "+strconv.FormatBool(on))
	return err
}

func restoreMacAudio(undo privacyUndo) error { return setMacMute(undo, false) }

func MuteOutput() (RestoreMute, error) {
	uid, err := defaultOutputUID()
	if err != nil {
		return nil, err
	}
	undo := privacyUndo{Kind: "coreaudio", Target: uid}
	muted, err := deviceMute(uid, false, false)
	state := strconv.FormatBool(muted)
	if err != nil {
		undo.Kind = "mac-audio"
		state, err = audioCommand("osascript", "-e", "output muted of (get volume settings)")
		if err != nil {
			return nil, err
		}
	}
	return ApplyMute(state, "true", "false", recordedMute(undo, func(on bool) error { return setMacMute(undo, on) }))
}
