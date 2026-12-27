//go:build linux && !android && cgo

package viewer

/*
#include <SDL2/SDL.h>
#include "ui_linux.h"
*/
import "C"

import (
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"xdesk/server/internal/linuxclipboard"
)

var linuxScreenshotBusy atomic.Bool

// Honor the desktop's localized XDG path without executing shell settings.
func linuxScreenshotDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	desktop := filepath.Join(home, "Desktop")
	if config, err := os.UserConfigDir(); err == nil {
		data, _ := os.ReadFile(filepath.Join(config, "user-dirs.dirs"))
		for _, line := range strings.Split(string(data), "\n") {
			if value, ok := strings.CutPrefix(strings.TrimSpace(line), "XDG_DESKTOP_DIR="); ok {
				path, _ := strconv.Unquote(value)
				if rel, ok := strings.CutPrefix(path, "$HOME/"); ok {
					desktop = filepath.Join(home, rel)
				} else if filepath.IsAbs(path) {
					desktop = filepath.Clean(path)
				}
				break
			}
		}
	}
	if st, err := os.Stat(desktop); err == nil && st.IsDir() {
		return desktop, nil
	}
	return home, nil
}

//export xdeskLinuxScreenshot
func xdeskLinuxScreenshot(renderer unsafe.Pointer, x, y, width, height C.int) {
	linuxUIMu.RLock()
	s := linuxUISess
	linuxUIMu.RUnlock()
	if s == nil {
		return
	}
	if renderer == nil || width <= 0 || height <= 0 {
		s.notifyTransientStatus(Localized("暂无可截取的视频画面", "No frame to capture"), 3*time.Second)
		return
	}
	// Keep the one outstanding RGBA readback within an 8K frame.
	if int64(width)*int64(height) > 8192*4320 {
		s.notifyTransientStatus(Localized("画面过大，请缩小窗口后重试", "Frame too large. Reduce the window size and try again."), 3*time.Second)
		return
	}
	if !linuxScreenshotBusy.CompareAndSwap(false, true) {
		s.notifyTransientStatus(Localized("正在保存截图", "Saving screenshot"), 2*time.Second)
		return
	}
	// Read the drawable on the SDL thread. Only the owned pixel buffer may
	// cross into the background encoder, never the renderer or texture.
	rect := C.SDL_Rect{x: x, y: y, w: width, h: height}
	img := image.NewNRGBA(image.Rect(0, 0, int(width), int(height)))
	if C.SDL_RenderReadPixels((*C.SDL_Renderer)(renderer), &rect, C.SDL_PIXELFORMAT_RGBA32, unsafe.Pointer(&img.Pix[0]), C.int(img.Stride)) != 0 {
		linuxScreenshotBusy.Store(false)
		s.notifyTransientStatus(Localized("读取视频画面失败", "Could not read the video frame"), 3*time.Second)
		return
	}
	go func() {
		defer linuxScreenshotBusy.Store(false)
		dir, err := linuxScreenshotDir()
		if err != nil {
			s.reportScreenshot("", err)
			return
		}
		name, err := saveScreenshotPNG(dir, img, linuxclipboard.WritePNG)
		if name != "" {
			name = filepath.Join(dir, name)
		}
		s.reportScreenshot(name, err)
	}()
}
