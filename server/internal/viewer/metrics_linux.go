//go:build linux && !android && cgo

package viewer

import (
	"fmt"
	"image/color"
	"strings"
)

// 5x7 uppercase/symbol bitmap glyphs (each byte is 5 bits wide, MSB on left).
var linuxGlyph5x7 = map[rune][7]byte{
	' ': {0, 0, 0, 0, 0, 0, 0},
	'-': {0, 0, 0, 0x1F, 0, 0, 0},
	'.': {0, 0, 0, 0, 0, 0x0C, 0x0C},
	'/': {0x01, 0x02, 0x04, 0x08, 0x10, 0, 0},
	':': {0, 0x0C, 0x0C, 0, 0x0C, 0x0C, 0},
	'(': {0x02, 0x04, 0x08, 0x08, 0x08, 0x04, 0x02},
	')': {0x08, 0x04, 0x02, 0x02, 0x02, 0x04, 0x08},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x0A, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
}

type rgbaCanvas struct {
	w, h int
	pix  []byte
}

func newRGBACanvas(w, h int) *rgbaCanvas {
	return &rgbaCanvas{w: w, h: h, pix: make([]byte, w*h*4)}
}

func (c *rgbaCanvas) setPixel(x, y int, col color.NRGBA) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	i := (y*c.w + x) * 4
	if col.A == 255 {
		c.pix[i], c.pix[i+1], c.pix[i+2], c.pix[i+3] = col.R, col.G, col.B, 255
		return
	}
	sa := uint32(col.A)
	da := uint32(c.pix[i+3])
	inv := 255 - sa
	c.pix[i] = byte((uint32(col.R)*sa + uint32(c.pix[i])*inv) / 255)
	c.pix[i+1] = byte((uint32(col.G)*sa + uint32(c.pix[i+1])*inv) / 255)
	c.pix[i+2] = byte((uint32(col.B)*sa + uint32(c.pix[i+2])*inv) / 255)
	outA := sa + (da*inv)/255
	if outA > 255 {
		outA = 255
	}
	c.pix[i+3] = byte(outA)
}

func (c *rgbaCanvas) fillRect(x, y, w, h int, col color.NRGBA) {
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			c.setPixel(xx, yy, col)
		}
	}
}

func (c *rgbaCanvas) strokeRect(x, y, w, h int, col color.NRGBA) {
	c.fillRect(x, y, w, 1, col)
	c.fillRect(x, y+h-1, w, 1, col)
	c.fillRect(x, y, 1, h, col)
	c.fillRect(x+w-1, y, 1, h, col)
}

func (c *rgbaCanvas) drawLine(x0, y0, x1, y1 int, col color.NRGBA) {
	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	dy := y1 - y0
	if dy < 0 {
		dy = -dy
	}
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	err := dx - dy
	for {
		c.setPixel(x0, y0, col)
		c.setPixel(x0, y0+1, col)
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

// Small hand-drawn glyphs for the Linux HUD. The bitmap renderer runs without
// a font library or installed CJK fonts. Rows are top to bottom, 11 bits wide.
var hudGlyphs = map[rune][11]uint16{
	'★': {0x020, 0x020, 0x070, 0x7ff, 0x3fe, 0x1fc, 0x0f8, 0x0f8, 0x1dc, 0x104, 0x000},
	'性': {0x104, 0x124, 0x164, 0x57f, 0x5a4, 0x504, 0x13e, 0x104, 0x104, 0x104, 0x17f},
	'能': {0x108, 0x229, 0x44b, 0x7ec, 0x009, 0x7cf, 0x448, 0x7cb, 0x44c, 0x7c9, 0x44f},
	'码': {0x7de, 0x102, 0x112, 0x212, 0x392, 0x69f, 0x281, 0x2bd, 0x381, 0x201, 0x006},
	'率': {0x020, 0x7ff, 0x240, 0x0f2, 0x024, 0x14a, 0x2f9, 0x020, 0x7ff, 0x020, 0x020},
	'尺': {0x3fe, 0x202, 0x202, 0x3fe, 0x220, 0x220, 0x210, 0x210, 0x408, 0x404, 0x403},
	'寸': {0x008, 0x008, 0x008, 0x7ff, 0x008, 0x208, 0x108, 0x088, 0x008, 0x008, 0x038},
	'丢': {0x00e, 0x3f0, 0x020, 0x3fe, 0x020, 0x020, 0x7ff, 0x040, 0x088, 0x104, 0x3fe},
	'帧': {0x108, 0x10f, 0x108, 0x7bf, 0x5a1, 0x5a9, 0x5a9, 0x5a9, 0x108, 0x114, 0x163},
	'声': {0x020, 0x7ff, 0x020, 0x3fe, 0x000, 0x3fe, 0x222, 0x3fe, 0x200, 0x200, 0x400},
	'音': {0x020, 0x3fe, 0x108, 0x090, 0x7ff, 0x000, 0x1fc, 0x104, 0x1fc, 0x104, 0x1fc},
	'开': {0x000, 0x3fe, 0x088, 0x088, 0x088, 0x7ff, 0x088, 0x088, 0x108, 0x108, 0x208},
	'关': {0x108, 0x090, 0x3fe, 0x020, 0x020, 0x7ff, 0x020, 0x050, 0x088, 0x104, 0x603},
}

func (c *rgbaCanvas) drawText(x, y int, s string, scale int, col color.NRGBA) {
	cx := x
	for _, r := range strings.ToUpper(s) {
		if glyph, ok := hudGlyphs[r]; ok {
			for row, bits := range glyph {
				for bit := 0; bit < 11; bit++ {
					if bits&(1<<(10-bit)) != 0 {
						c.fillRect(cx+bit*scale, y+row*scale-2, scale, scale, col)
					}
				}
			}
			cx += 12 * scale
			continue
		}
		g, ok := linuxGlyph5x7[r]
		if !ok {
			g = linuxGlyph5x7['-']
		}
		for row := 0; row < 7; row++ {
			bits := g[row]
			for bit := 0; bit < 5; bit++ {
				if (bits & (1 << (4 - bit))) != 0 {
					c.fillRect(cx+bit*scale, y+row*scale, scale, scale, col)
				}
			}
		}
		cx += 6 * scale
	}
}

func linuxModeTag(mode string) string {
	switch mode {
	case "lan":
		return "LAN"
	case "turn":
		return "TURN"
	case "ws-relay":
		return "RELAY"
	case "p2p", "quic":
		return "P2P"
	default:
		return "LINK"
	}
}

func formatStageLatencyLine(m ViewerMetrics) string {
	if m.HostEncodeP50Ms <= 0 && m.DecodePresentP50Ms <= 0 {
		return ""
	}
	var parts []string
	if m.HostEncodeP50Ms > 0 {
		parts = append(parts, fmt.Sprintf("ENC %.1fMS", m.HostEncodeP50Ms))
	}
	if m.DecodePresentP50Ms > 0 {
		parts = append(parts, fmt.Sprintf("DEC %.1fMS", m.DecodePresentP50Ms))
	}
	if m.FreezeCount > 0 {
		parts = append(parts, fmt.Sprintf("FREEZE %d", m.FreezeCount))
	}
	return strings.Join(parts, " / ")
}

func renderLinuxMetricsRGBA(m ViewerMetrics) ([]byte, int, int) {
	const w = 326
	stageLine := formatStageLatencyLine(m)
	h := 196
	if stageLine != "" {
		h += 16
	}
	cv := newRGBACanvas(w, h)

	cBg := color.NRGBA{24, 24, 27, 236}
	cBorder := color.NRGBA{63, 63, 70, 255}
	cSep := color.NRGBA{39, 39, 42, 255}
	cSubtle := color.NRGBA{36, 36, 40, 255}
	cText := color.NRGBA{250, 250, 250, 255}
	cMuted := color.NRGBA{161, 161, 170, 255}
	cGreen := color.NRGBA{16, 185, 129, 255}
	cAmber := color.NRGBA{245, 158, 11, 255}
	cRed := color.NRGBA{248, 113, 113, 255}

	cv.fillRect(0, 0, w, h, cBg)
	cv.strokeRect(0, 0, w, h, cBorder)

	// Header (32px)
	dotColor := cGreen
	if m.RTTMs < 0 {
		dotColor = cMuted
	} else if m.RTTMs > 80 {
		dotColor = cRed
	} else if m.RTTMs > 35 {
		dotColor = cAmber
	}
	cv.fillRect(12, 13, 7, 7, dotColor)
	cv.drawText(26, 13, Localized("性能", "METRICS"), 1, cText)

	codecTag := m.Codec
	if codecTag == "" || codecTag == "—" {
		codecTag = "-"
	}
	modeTag := linuxModeTag(m.ModeID)
	cw := len(codecTag)*6 + 12
	rx := w - 12 - cw
	cv.fillRect(rx, 8, cw, 17, cSubtle)
	cv.strokeRect(rx, 8, cw, 17, cBorder)
	cv.drawText(rx+6, 13, codecTag, 1, cText)

	mw := len(modeTag)*6 + 12
	rx -= mw + 6
	cv.fillRect(rx, 8, mw, 17, cSubtle)
	cv.strokeRect(rx, 8, mw, 17, cBorder)
	cv.drawText(rx+6, 13, modeTag, 1, cText)

	cv.fillRect(1, 32, w-2, 1, cSep)

	// 2x3 Metric Grid
	fpsVal := "-"
	if m.FPS >= 0 {
		fpsVal = fmt.Sprintf("%d", m.FPS)
	}
	rttVal := "-"
	rttCol := cText
	if m.RTTMs >= 0 {
		rttVal = fmt.Sprintf("%dMS", m.RTTMs)
		if m.RTTMs <= 35 {
			rttCol = cGreen
		} else if m.RTTMs <= 80 {
			rttCol = cAmber
		} else {
			rttCol = cRed
		}
	}
	brVal := "-"
	if m.BitrateKbps >= 1000 {
		brVal = fmt.Sprintf("%.1fM", float64(m.BitrateKbps)/1000.0)
	} else if m.BitrateKbps >= 0 {
		brVal = fmt.Sprintf("%dK", m.BitrateKbps)
	}
	resVal := "-"
	if m.Width > 0 && m.Height > 0 {
		resVal = fmt.Sprintf("%dX%d", m.Width, m.Height)
	}
	dropVal := fmt.Sprintf("%d", m.Dropped)
	dropCol := cText
	if m.Dropped > 0 {
		dropCol = cRed
	}
	audioVal := Localized("关", "MUTE")
	audioCol := cMuted
	if m.AudioOn {
		audioVal = Localized("开", "ON")
		audioCol = cGreen
	}

	cells := [6]struct {
		lbl string
		val string
		col color.NRGBA
	}{
		{"FPS", fpsVal, cText},
		{"RTT", rttVal, rttCol},
		{Localized("码率", "BITRATE"), brVal, cText},
		{Localized("尺寸", "RES"), resVal, cText},
		{Localized("丢帧", "DROP"), dropVal, dropCol},
		{Localized("声音", "AUDIO"), audioVal, audioCol},
	}

	colW := (w - 24) / 3
	for i, cell := range cells {
		cx := 12 + (i%3)*colW
		cy := 42 + (i/3)*42
		cv.drawText(cx, cy, cell.lbl, 1, cMuted)
		scale := 2
		if len(cell.val) >= 7 {
			scale = 1
			cv.drawText(cx, cy+14, cell.val, scale, cell.col)
		} else {
			cv.drawText(cx, cy+12, cell.val, scale, cell.col)
		}
	}

	// 30s FPS Sparkline
	chartX, chartY, chartW, chartH := 12, 130, w-24, 56
	cv.fillRect(chartX, chartY, chartW, chartH, cSubtle)
	cv.strokeRect(chartX, chartY, chartW, chartH, cBorder)
	cv.drawText(chartX+7, chartY+5, "FPS 30S", 1, cMuted)
	// The small bitmap font has a limited character set.
	switch m.FallbackCode {
	case "av1_host":
		cv.drawText(chartX+72, chartY+5, "HOST AV1 FALLBACK", 1, cMuted)
	case "av1_decoder":
		cv.drawText(chartX+72, chartY+5, "AV1 DECODE FAILED", 1, cMuted)
	case "av1_host_overloaded":
		cv.drawText(chartX+72, chartY+5, "AV1 ENCODER OVERLOAD", 1, cMuted)
	case "av1_decoder_overloaded":
		cv.drawText(chartX+72, chartY+5, "AV1 DECODER OVERLOAD", 1, cMuted)
	case "av1_display":
		cv.drawText(chartX+72, chartY+5, "AV1 DISPLAY LIMIT", 1, cMuted)
	case "av1_unavailable":
		cv.drawText(chartX+72, chartY+5, "AV1 CHECK FAILED", 1, cMuted)
	case "hdr_unavailable":
		cv.drawText(chartX+72, chartY+5, "HDR10 CHECK FAILED", 1, cMuted)
	}

	if len(m.FPSHistory) >= 2 {
		maxV := 60
		if m.FPSCap > maxV {
			maxV = m.FPSCap
		}
		for _, v := range m.FPSHistory {
			if v > maxV {
				maxV = v
			}
		}
		plotL := chartX + 7
		plotR := chartX + chartW - 7
		plotT := chartY + 18
		plotB := chartY + chartH - 6
		plotW := plotR - plotL
		plotH := plotB - plotT
		n := len(m.FPSHistory)
		prevX, prevY := 0, 0
		for i, v := range m.FPSHistory {
			if v < 0 {
				v = 0
			}
			if v > maxV {
				v = maxV
			}
			px := plotL + (plotW*i)/(n-1)
			py := plotB - (plotH*v)/maxV
			if i > 0 {
				cv.drawLine(prevX, prevY, px, py, cGreen)
			}
			prevX, prevY = px, py
		}
	}

	if stageLine != "" {
		cv.drawText(12, chartY+chartH+8, stageLine, 1, cMuted)
	}

	return cv.pix, w, h
}
