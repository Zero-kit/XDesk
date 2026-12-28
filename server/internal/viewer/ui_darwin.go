//go:build darwin && cgo

package viewer

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework AVFoundation -framework AudioToolbox -framework Cocoa -framework VideoToolbox -framework CoreMedia -framework CoreImage -framework CoreVideo -framework QuartzCore -framework IOSurface -framework Carbon -framework GameController -framework CoreHaptics
#include <stdlib.h>
#include "ui_darwin.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"xdesk/server/internal/stream"
)

var (
	uiMu      sync.RWMutex
	uiSession *Session
	uiVideo   macFrameRoute // guarded by uiMu
)

//export xdeskViewerOnMouseMove
func xdeskViewerOnMouseMove(nx, ny C.double) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendMouseAbs(float64(nx), float64(ny))
	}
}

//export xdeskViewerOnMouseRel
func xdeskViewerOnMouseRel(dx, dy C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendMouseRel(int(dx), int(dy))
	}
}

//export xdeskViewerOnMouseButton
func xdeskViewerOnMouseButton(btn, down C.int, nx, ny C.double) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendMouseButton(int(btn), down != 0, float64(nx), float64(ny))
	}
}

//export xdeskViewerOnMouseButtonRel
func xdeskViewerOnMouseButtonRel(btn, down C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendMouseButtonRel(int(btn), down != 0)
	}
}

//export xdeskViewerOnWheelXY
func xdeskViewerOnWheelXY(dx, dy C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendMouseWheelXY(int(dx), int(dy))
	}
}

//export xdeskViewerOnKey
func xdeskViewerOnKey(vk, down C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SendKey(uint16(vk), down != 0)
	}
}

//export xdeskViewerInputFocus
func xdeskViewerInputFocus(focused C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.gamepadBlurred.Store(focused == 0)
		if focused == 0 {
			s.resetInputAsync()
		}
	}
}

//export xdeskViewerOnPrefs
func xdeskViewerOnPrefs(quality *C.char, fps C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.changeNativeStreamPrefs(C.GoString(quality), int(fps))
	}
}

//export xdeskViewerOnTransportMode
func xdeskViewerOnTransportMode(mode *C.char) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		go s.SetTransportMode(C.GoString(mode))
	}
}

func SetNativeTransportMode(mode string) {
	m := C.CString(mode)
	defer C.free(unsafe.Pointer(m))
	C.xdesk_viewer_set_transport_mode(m)
}

func SetNativeStreamState(quality string, fps, bitrate int, pipeline string) {
	q, p := C.CString(quality), C.CString(pipeline)
	defer C.free(unsafe.Pointer(q))
	defer C.free(unsafe.Pointer(p))
	C.xdesk_viewer_stream_state(q, C.int(fps), C.int(bitrate), p)
}
func renderNativeDisplays(tabs []DisplayTab) {
	macViewTabs.Lock()
	pruneHiddenDisplays(tabs, macViewTabs.stopped, macViewTabs.detached)
	macViewTabs.Unlock()
	type segment struct {
		ID        uint32        `json:"id"`
		Label     string        `json:"label"`
		Tip       string        `json:"tip"`
		Active    bool          `json:"active"`
		Hidden    bool          `json:"hidden"`
		Managed   bool          `json:"managed"`
		Removable bool          `json:"removable"`
		Name      string        `json:"name"`
		Width     int           `json:"width"`
		Height    int           `json:"height"`
		Hz        int           `json:"refresh_rate"`
		Main      bool          `json:"main"`
		Modes     []DisplayMode `json:"modes"`
	}
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	control := s != nil && !s.ViewOnly()
	segments := make([]segment, len(tabs))
	for i, t := range tabs {
		label := t.Name
		if mark := t.marker(); mark != "" {
			label = mark + " " + label
		}
		segments[i] = segment{ID: t.ID, Label: label, Tip: t.tooltip(), Active: t.Active,
			Hidden: macDisplayHidden(t.ID) && !t.Active, Managed: control && t.Managed,
			Removable: control && t.Managed && t.Virtual && t.Removable && len(tabs) > 1,
			Name:      t.Name, Width: t.Width, Height: t.Height, Hz: t.RefreshRate, Main: t.Main, Modes: t.Modes}
	}
	canAdd := control && s.RemoteOS() == "windows" && canAddManagedDisplay(tabs)
	presets, supported := extensionModeChoices(tabs)
	data, _ := json.Marshal(map[string]any{"displays": segments, "canAdd": canAdd, "creationPresets": presets, "creationModes": supported, "busy": s.displayBusy()})
	n := C.CString(string(data))
	defer C.free(unsafe.Pointer(n))
	C.xdesk_viewer_display(n)
}

func SetNativeMaxFPS(hz int) {
	C.xdesk_viewer_set_max_fps(C.int(hz))
}

func SetNativeClipboard(text string) {
	value := C.CString(text)
	defer C.free(unsafe.Pointer(value))
	C.xdesk_viewer_set_clipboard(value)
}

func SetNativeClipboardImage(pngBytes []byte) {
	if len(pngBytes) == 0 {
		return
	}
	C.xdesk_viewer_set_clipboard_image((*C.uint8_t)(unsafe.Pointer(&pngBytes[0])), C.int(len(pngBytes)))
}

//export xdeskViewerClipboardMode
func xdeskViewerClipboardMode() C.int {
	uiMu.RLock()
	defer uiMu.RUnlock()
	if uiSession == nil {
		return 0
	}
	return C.int(uiSession.routed().effectiveClipboard())
}

//export xdeskViewerSetClipboardMode
func xdeskViewerSetClipboardMode(mode C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	s.changeNativeClipboardMode(int(mode))
}

//export xdeskViewerOnClipboard
func xdeskViewerOnClipboard(text *C.char) C.int {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil && s.SendClipboard(C.GoString(text)) {
		return 1
	}
	return 0
}

//export xdeskViewerOnClipboardImage
func xdeskViewerOnClipboardImage(png *C.uint8_t, length C.int) C.int {
	if png == nil || length <= 0 {
		return 0
	}
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s == nil {
		return 0
	}
	raw := C.GoBytes(unsafe.Pointer(png), length)
	if s.SendClipboardImage(raw) {
		return 1
	}
	return 0
}

//export xdeskViewerOnShortcut
func xdeskViewerOnShortcut(combo *C.char) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		value := C.GoString(combo)
		switch value {
		case "files", "terminal", "workspace":
			go s.openTool(value)
		default:
			s.SendNativeShortcut(value)
		}
	}
}

//export xdeskViewerRemoteShortcuts
func xdeskViewerRemoteShortcuts() *C.char {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	items := s.NativeShortcuts()
	if len(items) == 0 {
		return nil
	}
	data, _ := json.Marshal(items)
	return C.CString(string(data))
}

//export xdeskViewerHidden
func xdeskViewerHidden(hidden C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SetHidden(hidden != 0)
	}
}

// Pass only a number to VideoToolbox. Reusing an attempt after warm relay
// recovery still starts a new generation, so an old image cannot acknowledge
// a new presentation or trigger recovery on the replacement transport.
type macFrameRoute struct {
	id    C.uint64_t
	codec string
	hdr10 bool
	VideoOwner
}

func macFrameID(codec string, hdr10 bool) C.uint64_t {
	uiMu.Lock()
	defer uiMu.Unlock()
	if uiSession == nil {
		return 0
	}
	owner := uiSession.VideoOwner()
	if owner.source == nil {
		return 0
	}
	// An asynchronous error from the previous format must not trigger
	// another fallback after AV1 or Main10 has already been replaced.
	if uiVideo.VideoOwner != owner || uiVideo.codec != codec || uiVideo.hdr10 != hdr10 {
		uiVideo = macFrameRoute{id: uiVideo.id + 1, VideoOwner: owner, codec: codec, hdr10: hdr10}
	}
	return uiVideo.id
}

func macFrameOwner(id C.uint64_t) (*Session, macFrameRoute) {
	uiMu.RLock()
	root, owner := uiSession, uiVideo
	uiMu.RUnlock()
	if root == nil || owner.id != id || !root.ownsVideo(owner.VideoOwner) {
		return nil, macFrameRoute{}
	}
	return root, owner
}

//export xdeskViewerPresented
func xdeskViewerPresented(id C.uint64_t) {
	if _, owner := macFrameOwner(id); owner.source != nil {
		owner.source.presentedFor(owner.attempt)
	}
}

//export xdeskViewerOnAV1Backlog
func xdeskViewerOnAV1Backlog(id C.uint64_t) {
	if _, owner := macFrameOwner(id); owner.source != nil {
		owner.attempt.lateAV1.Add(1)
	}
}

//export xdeskViewerOnRequestKeyframe
func xdeskViewerOnRequestKeyframe(id C.uint64_t) {
	if _, owner := macFrameOwner(id); owner.source != nil {
		owner.source.droppedFrames.Add(1)
		owner.source.requestDecoderKeyframe()
	}
}

//export xdeskViewerOnWindowClosed
func xdeskViewerOnWindowClosed() {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		// AppKit terminates the process as soon as this callback returns.
		waitForShutdown(250*time.Millisecond, s.Close)
	}
}

func NativeAV1Supported(_ bool, _, _ int) bool { return C.xdesk_av1_supported() != 0 }
func NativeHDR10Supported() bool               { return C.xdesk_hdr10_supported() != 0 }

//export xdeskViewerOnDecoderUnavailable
func xdeskViewerOnDecoderUnavailable(id C.uint64_t, format C.int) {
	if root, owner := macFrameOwner(id); root != nil {
		root.VideoDecoderFailedFor(owner.VideoOwner, format == C.XDeskHDR10, format == C.XDeskAVC)
	}
}

func EnqueueNativeFrame(data []byte, codec string, hdr10 bool) {
	if len(data) == 0 {
		return
	}
	id := macFrameID(codec, hdr10)
	if id == 0 {
		return
	}
	var config []byte
	var width, height, format int
	switch codec {
	case "AV1":
		format = C.XDeskAV1
		if stream.AV1DecoderReady(data) {
			var ok bool
			width, height, config, ok = stream.AV1Config(data)
			if !ok {
				xdeskViewerOnDecoderUnavailable(id, C.XDeskAV1)
				return
			}
		}
	case "H.265":
		format = C.XDeskHEVC
		if hdr10 {
			format = C.XDeskHDR10
		}
	default:
		format = C.XDeskAVC
	}
	// Only a complete random access unit can supersede queued references.
	// Bound the scan on ordinary slices. Larger headers just skip this optimization.
	var independent C.int
	if config != nil || (codec != "AV1" && decoderReady(data[:min(len(data), 4096)], codec)) {
		independent = 1
	}
	C.xdesk_viewer_enqueue_frame(id, independent, (*C.uint8_t)(unsafe.Pointer(&data[0])), C.int(len(data)), C.int(format),
		(*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(config))), C.int(len(config)), C.int(width), C.int(height))
}

func ShowNativeStreamHint() { C.xdesk_viewer_show_stream_hint() }

func SetNativeStatus(statusText, statsText string) {
	var cStatus, cStats *C.char
	if statusText != "\x00" {
		cStatus = C.CString(statusText)
		defer C.free(unsafe.Pointer(cStatus))
	}
	if statsText != "\x00" {
		cStats = C.CString(statsText)
		defer C.free(unsafe.Pointer(cStats))
	}
	C.xdesk_viewer_set_status(cStatus, cStats)
	if statsText != "\x00" && statsText != "" {
		refreshNativeMetrics()
	}
}

var nativeMetricsVisible atomic.Bool

//export xdeskMetricsVisible
func xdeskMetricsVisible(on C.int) {
	nativeMetricsVisible.Store(on != 0)
	refreshNativeMetrics()
}

func refreshNativeMetrics() {
	if !nativeMetricsVisible.Load() {
		return
	}
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		cm := C.CString(s.MetricsSnapshot(0, 0))
		defer C.free(unsafe.Pointer(cm))
		C.xdesk_viewer_set_metrics_text(cm)
	}
}

func RestoreNativePointer() { C.xdesk_viewer_restore_pointer() }

func SetNativeCursorShape(shape string) {
	cShape := C.CString(shape)
	defer C.free(unsafe.Pointer(cShape))
	C.xdesk_viewer_set_cursor_shape(cShape)
}

func SetNativeCursorImage(pngBase64 string, hotX, hotY int) {
	if pngBase64 == "" {
		return
	}
	cPNG := C.CString(pngBase64)
	defer C.free(unsafe.Pointer(cPNG))
	C.xdesk_viewer_set_cursor_image(cPNG, C.int(hotX), C.int(hotY))
}

//export xdeskViewerResetMouseMotion
func xdeskViewerResetMouseMotion() {
	uiMu.RLock()
	defer uiMu.RUnlock()
	if uiSession != nil {
		uiSession.routed().mouse.reset()
	}
}

func SetNativeCursorLock(locked bool, x, y int) {
	flag := C.int(0)
	if locked {
		flag = 1
	}
	C.xdesk_viewer_set_cursor_lock(flag, C.int(x), C.int(y))
}

func SetNativeVideoRotation(degrees int) {
	C.xdesk_viewer_set_rotation(C.int(degrees))
}

func RunNativeUI(title string, s *Session) {
	if s == nil {
		return
	}
	uiMu.Lock()
	uiSession = s
	uiMu.Unlock()
	defer func() {
		uiMu.Lock()
		if uiSession == s {
			uiSession = nil
			uiVideo = macFrameRoute{id: uiVideo.id}
		}
		uiMu.Unlock()
	}()

	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	labels, _ := json.Marshal(s.nativeClipboardLabels())
	clipboardLabels := C.CString(string(labels))
	defer C.free(unsafe.Pointer(clipboardLabels))
	audio := C.int(0)
	if s.audio.on() {
		audio = 1
	}
	SetNativeTransportMode(s.cfg.TransportMode)
	if st, ok := loadViewerWindowState(); ok {
		hasPos := C.int(0)
		if st.HasPos {
			hasPos = 1
		}
		maxFlag := C.int(0)
		if st.Maximized {
			maxFlag = 1
		}
		C.xdesk_viewer_set_initial_window(C.int(st.X), C.int(st.Y), C.int(st.Width), C.int(st.Height), hasPos, maxFlag)
	}
	initialTheme, _ := parseViewerTheme(os.Getenv("XDESK_THEME"))
	themeContext, stopTheme := context.WithCancel(context.Background())
	defer stopTheme()
	go watchViewerTheme(themeContext, initialTheme, func(theme viewerTheme) {
		C.xdesk_viewer_refresh_theme(C.int(theme))
	})
	C.xdesk_viewer_run(cTitle, clipboardLabels, audio, C.int(initialTheme))
}

//export xdeskViewerSaveWindowState
func xdeskViewerSaveWindowState(x, y, w, h, maximized C.int) {
	saveViewerWindowState(viewerWindowState{
		X:         int(x),
		Y:         int(y),
		Width:     int(w),
		Height:    int(h),
		HasPos:    true,
		Maximized: maximized != 0,
	})
}

//export xdeskViewerOnAudio
func xdeskViewerOnAudio(on C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SetAudio(on != 0)
	}
}

//export xdeskViewerIsViewOnly
func xdeskViewerIsViewOnly() C.int {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil && s.ViewOnly() {
		return 1
	}
	return 0
}

//export xdeskViewerSetViewOnly
func xdeskViewerSetViewOnly(on C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SetViewOnly(on != 0)
		refreshMacDisplays()
	}
}

//export xdeskViewerOnRemoteCursor
func xdeskViewerOnRemoteCursor(on C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SetRemoteCursor(on != 0)
	}
}

//export xdeskViewerOnChroma444
func xdeskViewerOnChroma444(on C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.changeNativeChroma444(on != 0)
	}
}

//export xdeskViewerOnMouseMode
func xdeskViewerOnMouseMode(mode C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	modes := [...]string{"auto", "relative", "absolute"}
	if s != nil && mode >= 0 && int(mode) < len(modes) {
		s.saveNativePreferences(map[string]any{"smartMouseMode": modes[mode]})
	}
}

func PlayNativePCM(pcm []int16) {
	if len(pcm) == 0 {
		C.xdesk_viewer_pcm(nil, 0)
		return
	}
	C.xdesk_viewer_pcm((*C.int16_t)(unsafe.Pointer(&pcm[0])), C.int(len(pcm)/2))
}

//export xdeskViewerSelectDisplay
func xdeskViewerSelectDisplay(id C.uint32_t) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		setMacDisplayViewing(s, uint32(id), false, false)
	}
}

//export xdeskViewerOnDropFile
func xdeskViewerOnDropFile(path *C.char) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil && path != nil {
		go s.SendFile(C.GoString(path))
	}
}

//export xdeskViewerRefreshStream
func xdeskViewerRefreshStream() {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		go s.RefreshStream()
	}
}

//export xdeskViewerChroma444
func xdeskViewerChroma444() C.int {
	uiMu.RLock()
	defer uiMu.RUnlock()
	if uiSession != nil && uiSession.routed().chroma444.Load() {
		return 1
	}
	return 0
}

//export xdeskViewerFixedShare
func xdeskViewerFixedShare() C.int {
	uiMu.RLock()
	defer uiMu.RUnlock()
	if uiSession != nil && uiSession.fixedScreenShare() {
		return 1
	}
	return 0
}

//export xdeskViewerPrivacyEnabled
func xdeskViewerPrivacyEnabled() C.int {
	uiMu.RLock()
	defer uiMu.RUnlock()
	if uiSession != nil && uiSession.routed().privacyMode.Load() {
		return 1
	}
	return 0
}

//export xdeskViewerSetPrivacyBlackout
func xdeskViewerSetPrivacyBlackout(on C.int) C.int {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil && s.SetPrivacyBlackout(on != 0) {
		return 1
	}
	return 0
}

//export xdeskViewerSetCmdCtrlSwap
func xdeskViewerSetCmdCtrlSwap(on C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		s.SetCmdCtrlSwap(on != 0)
	}
}

//export xdeskViewerNotifyStatus
func xdeskViewerNotifyStatus(msg *C.char) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil && msg != nil {
		s.notifyTransientStatus(C.GoString(msg), 2500000000)
	}
}

//export xdeskViewerPowerAction
func xdeskViewerPowerAction(action *C.char) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil && action != nil {
		go s.SendPowerAction(C.GoString(action))
	}
}

//export xdeskViewerOpenDisplay
func xdeskViewerOpenDisplay(id C.uint32_t) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		go s.detachMacDisplay(uint32(id))
	}
}

//export xdeskViewerCycleDisplay
func xdeskViewerCycleDisplay() C.int {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if cycleMacDisplay(s) {
		return 1
	}
	return 0
}

//export xdeskViewerStopViewing
func xdeskViewerStopViewing(id C.uint32_t) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s != nil {
		setMacDisplayViewing(s, uint32(id), true, false)
	}
}

//export xdeskViewerDisplayCommand
func xdeskViewerDisplayCommand(command C.int, id C.uint32_t, width, height, hz C.int) {
	uiMu.RLock()
	s := uiSession
	uiMu.RUnlock()
	if s == nil || s.ViewOnly() || s.RemoteOS() != "windows" {
		return
	}
	kinds := map[C.int]string{0: "display.extend", 1: "display.mode", 2: "display.remove"}
	if kind := kinds[command]; kind != "" {
		if command == 2 {
			nativeSelection.mu.Lock()
			allowed := canRemoveManagedDisplay(nativeSelection.confirmed, uint32(id))
			nativeSelection.mu.Unlock()
			if !allowed {
				return
			}
		}
		mode := DisplayMode{Width: int(width), Height: int(height), RefreshRate: int(hz)}
		s.requestDisplayOperation(kind, uint32(id), mode, refreshMacDisplays)
	}
}
