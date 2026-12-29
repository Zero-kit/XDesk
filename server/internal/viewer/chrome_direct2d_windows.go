package viewer

import (
	"log"
	"math"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"xdesk/server/internal/wincom"
)

var (
	createD2DFactory       = windows.NewLazySystemDLL("d2d1.dll").NewProc("D2D1CreateFactory")
	createDWriteFactory    = windows.NewLazySystemDLL("dwrite.dll").NewProc("DWriteCreateFactory")
	chromeGetCurrentObject = gdi32DLL.NewProc("GetCurrentObject")
	chromeGetObjectW       = gdi32DLL.NewProc("GetObjectW")
	iidD2DFactory          = wincom.GUID{Data1: 0x06152247, Data2: 0x6f50, Data3: 0x465a, Data4: [8]byte{0x92, 0x45, 0x11, 0x8b, 0xfd, 0x3b, 0x60, 0x07}}
	iidDWriteFactory       = wincom.GUID{Data1: 0xb859ee5a, Data2: 0xd838, Data3: 0x4b5b, Data4: [8]byte{0xa2, 0xe8, 0x1a, 0xdc, 0x7d, 0x93, 0xdb, 0x48}}
	chrome                 chromeRenderer // Window thread only.
)

type chromeRenderer struct {
	firstFrame                     bool
	frameFailed                    bool
	factory, writer, target, brush *wincom.Object
	dc                             uintptr
	unavailable                    bool
	formats                        map[chromeFontKey]*wincom.Object
	brushColor                     uintptr
	brushSet                       bool
}
type chromeFontKey struct {
	face         [32]uint16
	size, weight int32
	flags        uintptr
	english      bool
}
type chromeLogFont struct {
	height, width, escapement, orientation, weight int32
	flags                                          [8]byte
	face                                           [32]uint16
}
type chromeRect struct{ l, t, r, b float32 }

func rgbaChrome(color uintptr) [4]float32 {
	return [4]float32{float32(color&255) / 255, float32(color>>8&255) / 255, float32(color>>16&255) / 255, 1}
}

func beginWinChrome(dc uintptr, size winRect, bg uintptr) bool {
	if unsafe.Sizeof(uintptr(0)) != 8 || chrome.unavailable || chrome.dc != 0 || dc == 0 {
		return false
	}
	if chrome.factory == nil {
		if createD2DFactory.Find() != nil || createDWriteFactory.Find() != nil {
			chrome.unavailable = true
			return false
		}
		hr, _, _ := createD2DFactory.Call(0, uintptr(unsafe.Pointer(&iidD2DFactory)), 0, uintptr(unsafe.Pointer(&chrome.factory)))
		if int32(hr) < 0 || chrome.factory == nil {
			chrome.unavailable = true
			return false
		}
		hr, _, _ = createDWriteFactory.Call(0, uintptr(unsafe.Pointer(&iidDWriteFactory)), uintptr(unsafe.Pointer(&chrome.writer)))
		if int32(hr) < 0 || chrome.writer == nil {
			chrome.unavailable = true
			return false
		}
		chrome.formats = make(map[chromeFontKey]*wincom.Object)
	}
	if chrome.target == nil {
		// Draw in pixels at 96 logical DPI. Win32 layout has already scaled
		// every rectangle for the window's current monitor DPI.
		props := struct {
			kind, format, alpha uint32
			dpiX, dpiY          float32
			usage, feature      uint32
		}{format: 87, alpha: 3, dpiX: 96, dpiY: 96} // BGRA8, ignore alpha
		var err error
		chrome.target, err = chrome.factory.GetObject("CreateDCRenderTarget", 16, unsafe.Pointer(&props))
		if err != nil {
			chrome.unavailable = true
			return false
		}
		chrome.target.Call(34, 1) // ClearType on the opaque chrome surface.
	}
	if chrome.target.Invoke("BindDC", 57, dc, unsafe.Pointer(&size)) != nil {
		return false
	}
	chrome.dc = dc
	chrome.frameFailed = false
	color := rgbaChrome(bg)
	chrome.target.Call(48) // BeginDraw
	chrome.target.Call(47, unsafe.Pointer(&color))
	return true
}

// Paint a popup into a compatible bitmap before copying it to the window.
func paintWinPopup(hwnd uintptr, draw func(hwnd, memDC uintptr, rc winRect, dpi int32)) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc winRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	if w <= 0 || h <= 0 {
		return
	}

	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
	oldBmp, _, _ := procSelectObject.Call(memDC, bmp)
	defer func() {
		procSelectObject.Call(memDC, oldBmp)
		procDeleteObject.Call(bmp)
		procDeleteDC.Call(memDC)
	}()

	draw(hwnd, memDC, rc, winDPI(hwnd))
	if !endWinChrome(memDC, hwnd) {
		return
	}
	procBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, 0x00CC0020)
}

func endWinChrome(dc, hwnd uintptr) bool {
	if chrome.dc != dc {
		return true
	} // The caller used the GDI fallback.
	chrome.dc = 0
	err := chrome.target.Invoke("EndDraw", 49, 0, 0)
	if err == nil && !chrome.frameFailed {
		if !chrome.firstFrame {
			log.Print("[viewer/win] toolbar, menu and metrics renderer=Direct2D+DirectWrite")
			chrome.firstFrame = true
		}
		return true
	}
	if chrome.frameFailed || err != nil && !strings.Contains(err.Error(), "0x8899000c") {
		chrome.unavailable = true
		log.Printf("[viewer/win] chrome renderer falling back to GDI: frame failed=%t err=%v", chrome.frameFailed, err)
	}

	if chrome.brush != nil {
		chrome.brush.Release()
		chrome.brush = nil
	}
	chrome.brushSet = false
	chrome.target.Release()
	chrome.target = nil
	procInvalidateRect.Call(hwnd, 0, 0)
	return false
}

func releaseWinChrome() {
	for _, format := range chrome.formats {
		format.Release()
	}
	for _, obj := range []*wincom.Object{chrome.brush, chrome.target, chrome.writer, chrome.factory} {
		if obj != nil {
			obj.Release()
		}
	}
	chrome = chromeRenderer{}
}

func chromeColorBrush(color uintptr) *wincom.Object {
	if chrome.brushSet && chrome.brushColor == color {
		return chrome.brush
	}
	rgba := rgbaChrome(color)
	if chrome.brush == nil {
		var err error
		chrome.brush, err = chrome.target.GetObject("CreateSolidColorBrush", 8, unsafe.Pointer(&rgba), 0)
		if err != nil {
			return nil
		}
	} else {
		chrome.brush.Call(8, unsafe.Pointer(&rgba)) // ID2D1SolidColorBrush::SetColor
	}
	chrome.brushColor, chrome.brushSet = color, true
	return chrome.brush
}

func chromeBoxGeometry(rc winRect) chromeRect {
	return chromeRect{float32(rc.Left), float32(rc.Top), float32(rc.Right), float32(rc.Bottom)}
}

func chromeRoundBox(dc uintptr, rc winRect, radius int32, fill, border uintptr, hasBorder bool) bool {
	if chrome.dc != dc {
		return false
	}
	if rc.Right <= rc.Left || rc.Bottom <= rc.Top {
		return true
	}
	shape := struct {
		bounds chromeRect
		rx, ry float32
	}{chromeBoxGeometry(rc), float32(radius), float32(radius)}
	if brush := chromeColorBrush(fill); brush != nil {
		chrome.target.Call(19, unsafe.Pointer(&shape), brush)
	}
	if hasBorder {
		shape.bounds.l += 0.5
		shape.bounds.t += 0.5
		shape.bounds.r -= 0.5
		shape.bounds.b -= 0.5
		shape.rx = max(0, shape.rx-0.5)
		shape.ry = max(0, shape.ry-0.5)
		if brush := chromeColorBrush(border); brush != nil {
			chrome.target.CallWithABI(18, chromeRoundBoxEntry, unsafe.Pointer(&shape), brush, math.Float32bits(1), 0)
		}
	}
	return true
}

func chromeFill(dc uintptr, rc winRect, color uintptr) bool {
	if chrome.dc != dc {
		return false
	}
	if brush := chromeColorBrush(color); brush != nil {
		r := chromeBoxGeometry(rc)
		chrome.target.Call(17, unsafe.Pointer(&r), brush)
	}
	return true
}

func chromeEllipse(dc uintptr, x, y, w, h int32, color uintptr) bool {
	if chrome.dc != dc {
		return false
	}
	rx, ry := float32(w)/2, float32(h)/2
	ellipse := [4]float32{float32(x) + rx, float32(y) + ry, rx, ry}
	if brush := chromeColorBrush(color); brush != nil {
		chrome.target.Call(21, unsafe.Pointer(&ellipse), brush)
	}
	return true
}

func packedChromePoint(x, y float32) uint64 {
	return uint64(math.Float32bits(x)) | uint64(math.Float32bits(y))<<32
}

func chromeLine(dc uintptr, x, y, x2, y2, width int32, color uintptr) bool {
	if chrome.dc != dc {
		return false
	}
	if brush := chromeColorBrush(color); brush != nil {
		offset := float32(width%2) * 0.5
		chrome.target.CallWithABI(15, chromeLineEntry, packedChromePoint(float32(x)+offset, float32(y)+offset),
			packedChromePoint(float32(x2)+offset, float32(y2)+offset), brush, math.Float32bits(float32(width)), 0)
	}
	return true
}

func chromeFormat(dc uintptr, flags uintptr) *wincom.Object {
	if chrome.dc != dc || chrome.writer == nil {
		return nil
	}
	hfont, _, _ := chromeGetCurrentObject.Call(dc, 6)
	var font chromeLogFont
	if r, _, _ := chromeGetObjectW.Call(hfont, unsafe.Sizeof(font), uintptr(unsafe.Pointer(&font))); r == 0 {
		return nil
	}
	size := font.height
	if size < 0 {
		size = -size
	}
	if size == 0 {
		return nil
	}
	key := chromeFontKey{font.face, size, font.weight, flags, English()}
	if f := chrome.formats[key]; f != nil {
		return f
	}
	if len(chrome.formats) >= 128 {
		for k, f := range chrome.formats {
			f.Release()
			delete(chrome.formats, k)
		}
	}
	locale := "zh-CN"
	if key.english {
		locale = "en-US"
	}
	f, err := chrome.writer.GetObjectWithABI("CreateTextFormat", 15, chromeTextFormatEntry, unsafe.Pointer(&font.face[0]), 0, font.weight, 0, 5, math.Float32bits(float32(size)), unsafe.Pointer(utf16Ptr(locale)))
	if err != nil {
		return nil
	}
	align := 0
	if flags&dtCenter != 0 {
		align = 2
	}
	f.Call(3, align)
	if flags&dtVCenter != 0 {
		f.Call(4, 2)
	}
	if flags&dtSingleLine != 0 {
		f.Call(5, 1)
	}
	if flags&dtEndEllipsis != 0 {
		sign, err := chrome.writer.GetObject("CreateEllipsisTrimmingSign", 20, f)
		if err == nil {
			trim := [3]uint32{1}
			f.Call(9, unsafe.Pointer(&trim), sign)
			sign.Release()
		}
	}
	chrome.formats[key] = f
	return f
}

func chromeText(dc uintptr, text []uint16, rc winRect, color, flags uintptr) bool {
	if chrome.dc != dc {
		return false
	}
	format, brush := chromeFormat(dc, flags), chromeColorBrush(color)
	if format != nil && brush != nil {
		r := chromeBoxGeometry(rc)
		chrome.target.Call(27, unsafe.Pointer(&text[0]), len(text)-1, format, unsafe.Pointer(&r), brush, 2, 0)
	} else {
		chrome.frameFailed = true
	}
	return true
}

func measureChromeText(dc uintptr, text []uint16) (int32, bool) {
	format := chromeFormat(dc, dtSingleLine)
	if format == nil {
		return 0, false
	}
	limit := math.Float32bits(16384)
	layout, err := chrome.writer.GetObjectWithABI("CreateTextLayout", 18, chromeTextLayoutEntry, unsafe.Pointer(&text[0]), len(text)-1, format, limit, limit)
	if err != nil {
		return 0, false
	}
	defer layout.Release()
	var metrics struct {
		left, top, width, trailing, height, layoutW, layoutH float32
		depth, lines                                         uint32
	}
	if layout.Invoke("GetMetrics", 60, unsafe.Pointer(&metrics)) != nil {
		return 0, false
	}
	return int32(math.Ceil(float64(metrics.trailing))), true
}

func fillWinChromeRect(dc uintptr, rc winRect, color uintptr) {
	if chromeFill(dc, rc, color) {
		return
	}
	brush, _, _ := procCreateSolidBrush.Call(color)
	procFillRect.Call(dc, uintptr(unsafe.Pointer(&rc)), brush)
	procDeleteObject.Call(brush)
}

func fillWinChromeDot(dc uintptr, x, y, size int32, color uintptr) {
	if chromeEllipse(dc, x, y, size, size, color) {
		return
	}
	brush, _, _ := procCreateSolidBrush.Call(color)
	nullPen, _, _ := procGetStockObject.Call(8)
	oldBrush, _, _ := procSelectObject.Call(dc, brush)
	oldPen, _, _ := procSelectObject.Call(dc, nullPen)
	procEllipse.Call(dc, uintptr(x), uintptr(y), uintptr(x+size), uintptr(y+size))
	procSelectObject.Call(dc, oldBrush)
	procSelectObject.Call(dc, oldPen)
	procDeleteObject.Call(brush)
}

func strokeWinChromeLine(dc uintptr, from, to winPoint, width int32, color uintptr) {
	if chromeLine(dc, from.X, from.Y, to.X, to.Y, width, color) {
		return
	}
	pen, _, _ := procCreatePen.Call(0, uintptr(width), color)
	old, _, _ := procSelectObject.Call(dc, pen)
	procMoveToEx.Call(dc, uintptr(from.X), uintptr(from.Y), 0)
	procLineTo.Call(dc, uintptr(to.X), uintptr(to.Y))
	procSelectObject.Call(dc, old)
	procDeleteObject.Call(pen)
}
