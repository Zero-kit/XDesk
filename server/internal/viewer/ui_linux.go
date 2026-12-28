//go:build linux && !android && cgo

package viewer

/*
#cgo pkg-config: sdl2 libavcodec libavutil
#cgo LDFLAGS: -lpthread
#include <stdlib.h>
#include "ui_linux.h"
*/
import "C"

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"unsafe"
	"xdesk/server/internal/linuxclipboard"
	"xdesk/server/internal/stream"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

//go:embed icon_32.png
var linuxViewerIconPNG []byte

var (
	linuxUIMu   sync.RWMutex
	linuxUISess *Session
	linuxVideo  linuxFrameRoute
)

//export xdeskLinuxSetViewOnly
func xdeskLinuxSetViewOnly(on C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SetViewOnly(on != 0)
		refreshLinuxDisplayMenu()
	}
}

//export xdeskLinuxOnMouseMove
func xdeskLinuxOnMouseMove(nx, ny C.double) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SendMouseAbs(float64(nx), float64(ny))
	}
}

//export xdeskLinuxOnMouseRel
func xdeskLinuxOnMouseRel(dx, dy C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SendMouseRel(int(dx), int(dy))
	}
}

//export xdeskLinuxOnMouseButton
func xdeskLinuxOnMouseButton(btn, down C.int, nx, ny C.double) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SendMouseButton(int(btn), down != 0, float64(nx), float64(ny))
	}
}

//export xdeskLinuxOnMouseButtonRel
func xdeskLinuxOnMouseButtonRel(btn, down C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SendMouseButtonRel(int(btn), down != 0)
	}
}

//export xdeskLinuxOnWheel
func xdeskLinuxOnWheel(dx, dy C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SendMouseWheelXY(int(dx), int(dy))
	}
}

//export xdeskLinuxOnKey
func xdeskLinuxOnKey(vk, down C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SendKey(uint16(vk), down != 0)
	}
}

//export xdeskLinuxOnClipboard
func xdeskLinuxOnClipboard(text *C.char) C.int {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil && s.SendClipboard(C.GoString(text)) {
		return 1
	}
	return 0
}

//export xdeskLinuxOnPrefs
func xdeskLinuxOnPrefs(quality *C.char, fps C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.changeNativeStreamPrefs(C.GoString(quality), int(fps))
	}
}

//export xdeskLinuxOnMouseMode
func xdeskLinuxOnMouseMode(mode C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	modes := [...]string{"auto", "relative", "absolute"}
	if s != nil && mode >= 0 && int(mode) < len(modes) {
		s.saveNativePreferences(map[string]any{"smartMouseMode": modes[mode]})
	}
}

//export xdeskLinuxToggleChroma
func xdeskLinuxToggleChroma() {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.changeNativeChroma444(!s.routed().chroma444.Load())
	}
}

//export xdeskLinuxOnTransportMode
func xdeskLinuxOnTransportMode(mode *C.char) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		go s.SetTransportMode(C.GoString(mode))
	}
}

//export xdeskLinuxNextDisplay
func xdeskLinuxNextDisplay() {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil && !cycleNativeDisplay(s) {
		s.notifyTransientStatus(Localized("没有其他可切换的显示器", "No other display available"), 2*time.Second)
	}
}

//export xdeskLinuxOnAudio
func xdeskLinuxOnAudio(on C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SetAudio(on != 0)
	}
}

//export xdeskLinuxResetInput
func xdeskLinuxResetInput() {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.resetInputAsync()
	}
}

//export xdeskLinuxHidden
func xdeskLinuxHidden(hidden C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SetHidden(hidden != 0)
	}
}

// Only pass an integer through the C decoder and SDL. Returning to a warm
// relay reuses its attempt but not its video epoch. A format change also
// invalidates pending output and failures from the previous decoder.
type linuxFrameRoute struct {
	id    C.uint64_t
	owner VideoOwner
	codec string
}

func linuxFrameID(codec string) C.uint64_t {
	linuxUIMu.Lock()
	defer linuxUIMu.Unlock()
	if linuxUISess == nil {
		return 0
	}
	owner := linuxUISess.VideoOwner()
	if owner.source == nil {
		return 0
	}
	if linuxVideo.owner != owner || linuxVideo.codec != codec {
		linuxVideo = linuxFrameRoute{id: linuxVideo.id + 1, owner: owner, codec: codec}
	}
	return linuxVideo.id
}

func linuxFrameOwner(id C.uint64_t) (*Session, VideoOwner) {
	linuxUIMu.RLock()
	s, route := linuxUISess, linuxVideo
	linuxUIMu.RUnlock()
	if s == nil || id == 0 || id != route.id || !s.ownsVideo(route.owner) {
		return nil, VideoOwner{}
	}
	return s, route.owner
}

//export xdeskLinuxPresented
func xdeskLinuxPresented(id C.uint64_t) {
	if s, owner := linuxFrameOwner(id); s != nil {
		s.VideoPresentedFor(owner)
	}
}

//export xdeskLinuxOnRequestKeyframe
func xdeskLinuxOnRequestKeyframe(id C.uint64_t) {
	if _, owner := linuxFrameOwner(id); owner.source != nil {
		owner.source.requestDecoderKeyframe()
	}
}

//export xdeskLinuxOnWindowClosed
func xdeskLinuxOnWindowClosed() {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		go s.Close()
	}
}

//export xdeskLinuxOnDropFile
func xdeskLinuxOnDropFile(path *C.char) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil && path != nil {
		go s.SendFile(C.GoString(path))
	}
}

// The AV1 path currently uses dav1d/libaom. Leave it available for
// explicit requests and fixed shares, but avoid it for automatic mode.
func NativeAV1Supported(hardwareOnly bool, _, _ int) bool {
	return !hardwareOnly && C.xdesk_linux_supports_av1() != 0
}
func NativeHDR10Supported() bool { return false }

//export xdeskLinuxOnDecoderUnavailable
func xdeskLinuxOnDecoderUnavailable(id C.uint64_t, avc444 C.int) {
	if s, owner := linuxFrameOwner(id); s != nil {
		s.VideoDecoderFailedFor(owner, false, avc444 != 0)
	}
}

func EnqueueNativeFrame(data []byte, codec string, _ bool) {
	if len(data) == 0 {
		return
	}
	id := linuxFrameID(codec)
	if id == 0 {
		return
	}
	var format, key C.int
	switch codec {
	case "H.265":
		format = C.XD_CODEC_HEVC
	case "AV1":
		format = C.XD_CODEC_AV1
		if stream.AV1DecoderReady(data) {
			if _, _, _, ok := stream.AV1Config(data); !ok {
				xdeskLinuxOnDecoderUnavailable(id, 0)
				return
			}
			key = 1
		}
	default:
		format = C.XD_CODEC_H264
	}
	drops := C.xdesk_linux_enqueue_frame((*C.uint8_t)(unsafe.Pointer(&data[0])), C.int(len(data)), format, key, id)
	if drops != 0 {
		if s, owner := linuxFrameOwner(id); s != nil {
			if drops < 0 {
				owner.source.requestDecoderKeyframe()
				drops = 1
			}
			s.VideoDecodeFeedback(owner, int64(drops), false)
		}
	}
}

func ShowNativeStreamHint() {
	w, h := int(C.XD_HINT_W), int(C.XD_HINT_H)
	bitmap := image.NewNRGBA(image.Rect(0, 0, w, h))
	background := color.NRGBA{24, 24, 27, 236}
	border := color.NRGBA{63, 63, 70, 255}
	buttonBackground := color.NRGBA{39, 39, 42, 255}
	foreground := color.NRGBA{244, 244, 245, 255}
	button := image.Rect(w-38, 4, w-5, h-4)
	draw.Draw(bitmap, bitmap.Bounds(), image.NewUniform(border), image.Point{}, draw.Src)
	draw.Draw(bitmap, bitmap.Bounds().Inset(1), image.NewUniform(background), image.Point{}, draw.Src)
	draw.Draw(bitmap, button, image.NewUniform(border), image.Point{}, draw.Src)
	draw.Draw(bitmap, button.Inset(1), image.NewUniform(buttonBackground), image.Point{}, draw.Src)
	text := font.Drawer{Dst: bitmap, Src: image.NewUniform(foreground), Face: basicfont.Face7x13, Dot: fixed.P(10, 22)}
	text.DrawString("Top edge: tabs   F11   Ctrl+Alt+O: menu")
	text.Dot = fixed.P(w-29, 22)
	text.DrawString("OK")
	C.xdesk_linux_set_stream_hint((*C.uint8_t)(unsafe.Pointer(&bitmap.Pix[0])))
}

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
	C.xdesk_linux_set_status(cStatus, cStats)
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
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		pix, mw, mh := renderLinuxMetricsRGBA(s.MetricsData(0, 0))
		if len(pix) > 0 && mw > 0 && mh > 0 {
			C.xdesk_linux_set_metrics_rgba((*C.uint8_t)(unsafe.Pointer(&pix[0])), C.int(mw), C.int(mh))
		}
	}
}

func SetNativeStreamState(quality string, fps, bitrate int, pipeline string) {
	linuxStreamState.Store(&linuxStreamInfo{quality, fps, bitrate, pipeline})
}

func RestoreNativePointer() { C.xdesk_linux_restore_pointer() }

func SetNativeMaxFPS(hz int) { linuxMaxHz.Store(int32(hz)) }

//export xdeskLinuxSelectDisplay
func xdeskLinuxSelectDisplay(id C.uint32_t) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		selectNativeDisplay(s, uint32(id))
	}
}

func renderNativeDisplays(tabs []DisplayTab) {
	name := ""
	for _, tab := range tabs {
		if tab.Active {
			name = tab.Name
		}
	}
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	manage := s != nil && !s.ViewOnly() && s.RemoteOS() == "windows" && len(tabs) > 0
	if len(tabs) < 2 && !manage {
		C.xdesk_linux_tabs(nil, nil, 0, -1, -1)
	} else {
		count := min(len(tabs), int(C.XD_TAB_MAX))
		management := -1
		if manage {
			count = min(count, int(C.XD_TAB_MAX)-1)
			management = count
		}
		w, h := int(C.XD_TAB_W), int(C.XD_TAB_H)
		total := count
		if manage {
			total++
		}
		cv := newRGBACanvas(w*total, h)
		ids := make([]C.uint32_t, total)
		active := -1
		for i, t := range tabs[:count] {
			ids[i] = C.uint32_t(t.ID)
			bg, fg := color.NRGBA{39, 39, 42, 255}, color.NRGBA{244, 244, 245, 255}
			if t.Active {
				active = i
				bg, fg = fg, bg
			}
			cv.fillRect(i*w, 0, w-2, h, bg)
			label := strconv.Itoa(i+1) + t.marker()
			cv.drawText(i*w+(w-len([]rune(label))*12)/2, (h-14)/2, label, 2, fg)
		}
		if manage {
			label := "+"
			if s.displayBusy() != "" {
				label = "..."
			}
			cv.fillRect(count*w, 0, w-2, h, color.NRGBA{39, 39, 42, 255})
			cv.drawText(count*w+(w-len(label)*12)/2, (h-14)/2, label, 2, color.NRGBA{244, 244, 245, 255})
		}
		C.xdesk_linux_tabs((*C.uint8_t)(unsafe.Pointer(&cv.pix[0])), &ids[0], C.int(len(ids)), C.int(active), C.int(management))
	}

	n := C.CString(name)
	defer C.free(unsafe.Pointer(n))
	C.xdesk_linux_set_display(n)
}

func SetNativeClipboard(text string) {
	v := C.CString(text)
	defer C.free(unsafe.Pointer(v))
	C.xdesk_linux_set_clipboard(v)
}

func init() { nativeClipboardImages = linuxclipboard.Available() }

var linuxImageRead atomic.Bool

//export xdeskLinuxSyncClipboardImage
func xdeskLinuxSyncClipboardImage() {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s == nil || !s.routed().clipboardImages() || !linuxImageRead.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer linuxImageRead.Store(false)
		if data, ok := linuxclipboard.ReadPNG(); ok && s.routed().clipboardImages() {
			s.SendClipboardImage(data)
		}
	}()
}

// Serialize external writes without blocking control/ack processing. If the
// clipboard changes repeatedly while xclip or wl-copy is busy, keep the latest.
var linuxClipboardWrites struct {
	sync.Mutex
	pending []byte
	busy    bool
}

func SetNativeClipboardImage(data []byte) {
	if len(data) == 0 {
		return
	}
	w := &linuxClipboardWrites
	w.Lock()
	w.pending = data
	if !w.busy {
		w.busy = true
		go writeLinuxClipboardImages()
	}
	w.Unlock()
}

func writeLinuxClipboardImages() {
	w := &linuxClipboardWrites
	for {
		w.Lock()
		data := w.pending
		if data == nil {
			w.busy = false
			w.Unlock()
			return
		}
		w.pending = nil
		w.Unlock()
		linuxUIMu.RLock()
		s := linuxUISess
		linuxUIMu.RUnlock()
		if s != nil && s.routed().clipboardImages() && !linuxclipboard.WritePNG(data) {
			s.notifyTransientStatus(Localized("图片剪贴板写入失败", "Could not write the clipboard image"), 3*time.Second)
		}
	}
}

func SetNativeCursorShape(shape string) {
	s := C.CString(shape)
	defer C.free(unsafe.Pointer(s))
	C.xdesk_linux_set_cursor_shape(s)
}

func SetNativeCursorImage(pngBase64 string, hotX, hotY int) {
	if pngBase64 == "" {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(pngBase64)
	if err != nil || len(raw) == 0 {
		return
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return
	}
	b := decoded.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > 128 || h > 128 {
		return
	}
	rgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), decoded, b.Min, draw.Src)
	if hotX < 0 {
		hotX = 0
	} else if hotX >= w {
		hotX = w - 1
	}
	if hotY < 0 {
		hotY = 0
	} else if hotY >= h {
		hotY = h - 1
	}
	C.xdesk_linux_set_cursor_image((*C.uint8_t)(unsafe.Pointer(&rgba.Pix[0])), C.int(w), C.int(h), C.int(hotX), C.int(hotY))
}

//export xdeskViewerResetMouseMotion
func xdeskViewerResetMouseMotion() {
	linuxUIMu.RLock()
	defer linuxUIMu.RUnlock()
	if linuxUISess != nil {
		linuxUISess.routed().mouse.reset()
	}
}

func SetNativeCursorLock(locked bool, x, y int) {
	flag := C.int(0)
	if locked {
		flag = 1
	}
	C.xdesk_linux_set_cursor_lock(flag, C.int(x), C.int(y))
}

func SetNativeVideoRotation(degrees int) {
	C.xdesk_linux_set_rotation(C.int(degrees))
}

func PlayNativePCM(pcm []int16) {
	if len(pcm) == 0 {
		C.xdesk_linux_pcm(nil, 0)
		return
	}
	C.xdesk_linux_pcm((*C.int16_t)(unsafe.Pointer(&pcm[0])), C.int(len(pcm)/2))
}

func RunNativeUI(title string, s *Session) {
	if s == nil {
		return
	}
	linuxUIMu.Lock()
	linuxUISess = s
	linuxUIMu.Unlock()
	defer func() {
		linuxUIMu.Lock()
		if linuxUISess == s {
			linuxUISess = nil
			linuxVideo = linuxFrameRoute{id: linuxVideo.id}
		}
		linuxUIMu.Unlock()
	}()

	theme, _ := parseViewerTheme(os.Getenv("XDESK_THEME"))
	linuxMenuTheme.Store(int32(theme))
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go watchViewerTheme(ctx, theme, func(t viewerTheme) { linuxMenuTheme.Store(int32(t)) })

	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	cMode := C.CString(s.cfg.TransportMode)
	defer C.free(unsafe.Pointer(cMode))

	if img, _, err := image.Decode(bytes.NewReader(linuxViewerIconPNG)); err == nil {
		b := img.Bounds()
		rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
		if len(rgba.Pix) > 0 {
			C.xdesk_linux_set_icon((*C.uint8_t)(unsafe.Pointer(&rgba.Pix[0])), C.int(b.Dx()), C.int(b.Dy()))
		}
	}

	clip := C.int(0)
	if s.clipboardMode.Load() != clipOff {
		clip = 1
	}
	audio := C.int(0)
	if s.audio.on() {
		audio = 1
	}
	if st, ok := loadViewerWindowState(); ok {
		hasPos := C.int(0)
		if st.HasPos {
			hasPos = 1
		}
		maxFlag := C.int(0)
		if st.Maximized {
			maxFlag = 1
		}
		C.xdesk_linux_set_initial_window(C.int(st.X), C.int(st.Y), C.int(st.Width), C.int(st.Height), hasPos, maxFlag)
	}
	var tools *C.char
	if !s.ViewOnly() && os.Getenv("XDESK_TAURI_IPC") != "" && os.Getenv("XDESK_TAURI_IPC_TOKEN") != "" {
		tools = C.CString(Localized("Ctrl+Alt+4 文件 · Ctrl+Alt+5 终端 · Ctrl+Alt+6 多屏与应用", "Ctrl+Alt+4 Files · Ctrl+Alt+5 Terminal · Ctrl+Alt+6 Displays & apps"))
		defer C.free(unsafe.Pointer(tools))
	}
	hint := linuxControlsHint(s)
	controls := C.CString(hint)
	defer C.free(unsafe.Pointer(controls))
	viewOnly := C.int(0)
	if s.fixedScreenShare() {
		viewOnly = 2
	} else if s.ViewOnly() {
		viewOnly = 1
	}
	viewLabel := C.CString(Localized("仅观看", "View only"))
	defer C.free(unsafe.Pointer(viewLabel))
	enableView := C.CString(Localized("切换到仅观看 (Ctrl+Alt+V)", "Switch to view only (Ctrl+Alt+V)"))
	defer C.free(unsafe.Pointer(enableView))
	resumeControl := C.CString(Localized("恢复控制 (Ctrl+Alt+V)", "Resume control (Ctrl+Alt+V)"))
	defer C.free(unsafe.Pointer(resumeControl))
	viewPixels := linuxViewButtonPixels()
	C.xdesk_linux_run(cTitle, clip, audio, cMode, tools, controls, viewOnly, viewLabel,
		enableView, resumeControl, (*C.uint8_t)(unsafe.Pointer(&viewPixels[0])))
}

// Render the four mode/hover combinations once at twice the logical size.
func linuxViewButtonPixels() []byte {
	w, h := int(C.XD_VIEW_W)*2, int(C.XD_VIEW_H)*2
	var pixels []byte
	for i, fill := range []color.NRGBA{
		{39, 39, 42, 255}, {63, 63, 70, 255},
		{250, 250, 250, 255}, {228, 228, 231, 255},
	} {
		ink := color.NRGBA{244, 244, 245, 255}
		border := color.NRGBA{82, 82, 91, 255}
		if i >= 2 {
			ink, border = color.NRGBA{9, 9, 11, 255}, fill
		}
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		r := vector.NewRasterizer(w, h)
		paint := func(c color.NRGBA) {
			r.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{})
			r.Reset(w, h)
		}
		pill := func(inset float32) {
			right, bottom := float32(w)-inset, float32(h)-inset
			cy := float32(h) / 2
			leftCenter, rightCenter := cy, float32(w)-cy
			r.MoveTo(leftCenter, inset)
			r.LineTo(rightCenter, inset)
			r.CubeTo(right+2, inset, right+2, bottom, rightCenter, bottom)
			r.LineTo(leftCenter, bottom)
			r.CubeTo(inset-2, bottom, inset-2, inset, leftCenter, inset)
			r.ClosePath()
		}
		pill(1)
		paint(border)
		pill(3)
		paint(fill)

		cx, cy := float32(w)/2, float32(h)/2
		eye := func(rx, ry float32) {
			r.MoveTo(cx-rx, cy)
			r.QuadTo(cx, cy-ry, cx+rx, cy)
			r.QuadTo(cx, cy+ry, cx-rx, cy)
			r.ClosePath()
		}
		eye(17, 22)
		paint(ink)
		eye(13, 16)
		paint(fill)
		const radius = 4.0
		r.MoveTo(cx-radius, cy)
		r.CubeTo(cx-radius, cy-5.33, cx+radius, cy-5.33, cx+radius, cy)
		r.CubeTo(cx+radius, cy+5.33, cx-radius, cy+5.33, cx-radius, cy)
		r.ClosePath()
		paint(ink)
		pixels = append(pixels, img.Pix...)
	}
	return pixels
}

//export xdeskLinuxSaveWindowState
func xdeskLinuxSaveWindowState(x, y, w, h, maximized C.int) {
	saveViewerWindowState(viewerWindowState{
		X:         int(x),
		Y:         int(y),
		Width:     int(w),
		Height:    int(h),
		HasPos:    true,
		Maximized: maximized != 0,
	})
}

//export xdeskLinuxOpenTool
func xdeskLinuxOpenTool(index C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil && !s.ViewOnly() && !s.fixedScreenShare() && index >= 0 && index < 3 {
		go s.openTool([]string{"files", "terminal", "workspace"}[index])
	}
}
