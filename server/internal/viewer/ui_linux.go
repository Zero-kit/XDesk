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
	_ "embed"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"strconv"
	"sync"
	"unsafe"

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
)

//export xdeskLinuxSetViewOnly
func xdeskLinuxSetViewOnly(on C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SetViewOnly(on != 0)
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
func xdeskLinuxOnWheel(delta C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.SendMouseWheel(int(delta))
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
func xdeskLinuxOnMouseMode(relative C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		mode := "absolute"
		if relative != 0 {
			mode = "relative"
		}
		s.saveNativePreferences(map[string]any{"smartMouseMode": mode})
	}
}

//export xdeskLinuxToggleChroma
func xdeskLinuxToggleChroma() {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.changeNativeChroma444(!s.chroma444.Load())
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
	if s != nil {
		cycleNativeDisplay(s)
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
		go s.ResetInput()
	}
}

//export xdeskLinuxHidden
func xdeskLinuxHidden(hidden C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.hidden.Store(hidden != 0)
		go s.sendVisibility()
	}
}

//export xdeskLinuxPresented
func xdeskLinuxPresented() {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.presented()
	}
}

//export xdeskLinuxOnRequestKeyframe
func xdeskLinuxOnRequestKeyframe() {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s != nil {
		s.RequestKeyframe()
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

func EnqueueNativeFrame(annexB []byte, isHEVC bool) {
	if len(annexB) == 0 {
		return
	}
	flag := C.int(0)
	if isHEVC {
		flag = 1
	}
	C.xdesk_linux_enqueue_frame((*C.uint8_t)(unsafe.Pointer(&annexB[0])), C.int(len(annexB)), flag)
}

func ShowNativeStreamHint() {
	w, h := int(C.XD_HINT_W), int(C.XD_HINT_H)
	bitmap := image.NewNRGBA(image.Rect(0, 0, w, h))
	background := color.NRGBA{250, 250, 250, 244}
	border := color.NRGBA{212, 212, 216, 255}
	buttonBackground := color.NRGBA{244, 244, 245, 255}
	foreground := color.NRGBA{24, 24, 27, 255}
	if isLinuxDarkTheme() {
		background = color.NRGBA{24, 24, 27, 244}
		border = color.NRGBA{63, 63, 70, 255}
		buttonBackground = color.NRGBA{39, 39, 42, 255}
		foreground = color.NRGBA{244, 244, 245, 255}
	}
	button := image.Rect(w-38, 4, w-5, h-4)
	draw.Draw(bitmap, bitmap.Bounds(), image.NewUniform(border), image.Point{}, draw.Src)
	draw.Draw(bitmap, bitmap.Bounds().Inset(1), image.NewUniform(background), image.Point{}, draw.Src)
	draw.Draw(bitmap, button, image.NewUniform(border), image.Point{}, draw.Src)
	draw.Draw(bitmap, button.Inset(1), image.NewUniform(buttonBackground), image.Point{}, draw.Src)
	text := font.Drawer{Dst: bitmap, Src: image.NewUniform(foreground), Face: basicfont.Face7x13, Dot: fixed.P(10, 22)}
	text.DrawString("Top edge: tabs   F11   Ctrl+Alt+4/5/6")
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
		linuxUIMu.RLock()
		s := linuxUISess
		linuxUIMu.RUnlock()
		if s != nil {
			pix, mw, mh := renderLinuxMetricsRGBA(s.MetricsData(0, 0), isLinuxDarkTheme())
			if len(pix) > 0 && mw > 0 && mh > 0 {
				C.xdesk_linux_set_metrics_rgba((*C.uint8_t)(unsafe.Pointer(&pix[0])), C.int(mw), C.int(mh))
			}
		}
	}
}

func SetNativeStreamState(quality string, fps, bitrate int, pipeline string) {
	q, p := C.CString(quality), C.CString(pipeline)
	defer C.free(unsafe.Pointer(q))
	defer C.free(unsafe.Pointer(p))
	C.xdesk_linux_set_stream_state(q, C.int(fps), C.int(bitrate), p)
}

func SetNativeMaxFPS(_ int) {}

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
	manage := s != nil && s.RemoteOS() == "windows" && len(tabs) > 0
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

func SetNativeClipboardImage(_ []byte) {}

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

func SetNativeCursorLock(locked bool) {
	flag := C.int(0)
	if locked {
		flag = 1
	}
	C.xdesk_linux_set_cursor_lock(flag)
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
		}
		linuxUIMu.Unlock()
	}()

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
	if s.cfg.ClipboardEnabled {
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
	if os.Getenv("XDESK_TAURI_IPC") != "" && os.Getenv("XDESK_TAURI_IPC_TOKEN") != "" {
		tools = C.CString(Localized("Ctrl+Alt+4 文件 · Ctrl+Alt+5 终端 · Ctrl+Alt+6 多屏与应用", "Ctrl+Alt+4 Files · Ctrl+Alt+5 Terminal · Ctrl+Alt+6 Displays & apps"))
		defer C.free(unsafe.Pointer(tools))
	}
	controls := C.CString(Localized("Ctrl+Alt+1/2/3 画质 · Ctrl+Alt+D 切屏 · Ctrl+Alt+M 管理显示器 · Ctrl+Alt+V 仅观看 · Ctrl+Shift+I 性能", "Ctrl+Alt+1/2/3 Quality · Ctrl+Alt+D Display · Ctrl+Alt+M Manage displays · Ctrl+Alt+V View only · Ctrl+Shift+I Stats"))
	defer C.free(unsafe.Pointer(controls))
	viewOnly := C.int(0)
	if s.ViewOnly() {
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
		{16, 56, 44, 255}, {20, 73, 55, 255},
	} {
		ink := color.NRGBA{244, 244, 245, 255}
		border := color.NRGBA{82, 82, 91, 255}
		if i >= 2 {
			ink, border = color.NRGBA{110, 231, 183, 255}, color.NRGBA{20, 120, 88, 255}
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
	if s != nil && index >= 0 && index < 3 {
		go s.openTool([]string{"files", "terminal", "workspace"}[index])
	}
}
