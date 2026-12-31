package winclipboard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"math/bits"
)

const (
	maxPixels   = 16 << 20
	MaxDIBBytes = maxPixels*4 + 4096
)

func validClipboardDimensions(width, height int64) bool {
	return width > 0 && height > 0 && width <= 8192 && height <= 8192 && width*height <= maxPixels
}

type dibChannel struct {
	mask, max uint32
	shift     int
}

// UnpackDIB decodes the common high-color clipboard bitmap formats.
func UnpackDIB(raw []byte) *image.NRGBA {
	if len(raw) < 40 {
		return nil
	}
	headerSize := binary.LittleEndian.Uint32(raw)
	if headerSize < 40 || uint64(headerSize) > uint64(len(raw)) {
		return nil
	}
	width := int64(int32(binary.LittleEndian.Uint32(raw[4:])))
	height := int64(int32(binary.LittleEndian.Uint32(raw[8:])))
	topDown := height < 0
	if topDown {
		height = -height
	}
	if !validClipboardDimensions(width, height) || binary.LittleEndian.Uint16(raw[12:]) != 1 {
		return nil
	}
	bpp := int(binary.LittleEndian.Uint16(raw[14:]))
	compression := binary.LittleEndian.Uint32(raw[16:])
	pixOff := uint64(headerSize)
	var channels [4]dibChannel
	switch compression {
	case 0: // BI_RGB
		if bpp != 24 && bpp != 32 {
			return nil
		}
	case 3: // BI_BITFIELDS
		if (bpp != 16 && bpp != 32) || len(raw) < 52 || (headerSize != 40 && headerSize < 52) {
			return nil
		}
		if headerSize == 40 {
			pixOff += 12 // BITMAPINFOHEADER stores RGB masks immediately after the header.
		}
		var used uint32
		for i := range channels {
			if i == 3 && headerSize < 56 {
				break
			}
			mask := binary.LittleEndian.Uint32(raw[40+i*4:])
			if i == 3 && mask == 0 {
				break
			}
			shift := bits.TrailingZeros32(mask)
			maxValue := mask >> shift
			if mask == 0 || mask&used != 0 || bits.Len32(mask) > bpp || maxValue&(maxValue+1) != 0 {
				return nil
			}
			used |= mask
			channels[i] = dibChannel{mask, maxValue, shift}
		}
	default:
		return nil
	}
	// High-color DIBs may include an optional RGBQUAD color table.
	pixOff += 4 * uint64(binary.LittleEndian.Uint32(raw[32:]))
	w, h := int(width), int(height)
	stride := ((w*bpp + 31) / 32) * 4
	if pixOff+uint64(stride*h) > uint64(len(raw)) {
		return nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		srcY := y
		if !topDown {
			srcY = h - 1 - y
		}
		start := int(pixOff) + srcY*stride
		if compression == 0 && bpp == 32 {
			unpackBGRX(img.Pix[y*img.Stride:(y+1)*img.Stride], raw[start:start+stride])
			continue
		}
		for x := 0; x < w; x++ {
			src := start + x*(bpp/8)
			dst := img.Pix[y*img.Stride+x*4:][:4]
			dst[3] = 255
			if compression == 0 {
				dst[0], dst[1], dst[2] = raw[src+2], raw[src+1], raw[src]
				continue
			}
			pixel := uint32(binary.LittleEndian.Uint16(raw[src:]))
			if bpp == 32 {
				pixel = binary.LittleEndian.Uint32(raw[src:])
			}
			for i, channel := range channels {
				if channel.max != 0 {
					v := uint64((pixel & channel.mask) >> channel.shift)
					dst[i] = byte((v*255 + uint64(channel.max)/2) / uint64(channel.max))
				}
			}
		}
	}
	return img
}

// BI_RGB reserves the fourth byte. Swap red and blue in two pixels at a time
// and make both opaque, regardless of the reserved bytes supplied by Windows.
func unpackBGRX(dst, src []byte) {
	const blue = 0x000000ff000000ff
	const green = 0x0000ff000000ff00
	const opaque = 0xff000000ff000000
	x := 0
	for ; x+8 <= len(src); x += 8 {
		pair := binary.LittleEndian.Uint64(src[x:])
		rgba := (pair&blue)<<16 | (pair>>16)&blue | pair&green | opaque
		binary.LittleEndian.PutUint64(dst[x:], rgba)
	}
	if x < len(src) {
		dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x+2], src[x+1], src[x], 255
	}
}

// PackDIB writes a bottom-up 32-bit BI_RGB bitmap compatible with CF_DIB.
func PackDIB(img *image.NRGBA) []byte {
	if img == nil {
		return nil
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if !validClipboardDimensions(int64(w), int64(h)) {
		return nil
	}
	const header = 40
	raw := make([]byte, header+w*h*4)
	binary.LittleEndian.PutUint32(raw, header)
	binary.LittleEndian.PutUint32(raw[4:], uint32(w))
	binary.LittleEndian.PutUint32(raw[8:], uint32(h))
	binary.LittleEndian.PutUint16(raw[12:], 1)
	binary.LittleEndian.PutUint16(raw[14:], 32)
	binary.LittleEndian.PutUint32(raw[20:], uint32(len(raw)-header))
	for y := 0; y < h; y++ {
		src := img.Pix[img.PixOffset(bounds.Min.X, bounds.Max.Y-1-y):]
		dst := raw[header+y*w*4:]
		for x := 0; x < w*4; x += 4 {
			dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x+2], src[x+1], src[x], src[x+3]
		}
	}
	return raw
}

func DIBFromPNG(data []byte) []byte {
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || !validClipboardDimensions(int64(config.Width), int64(config.Height)) {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	if nrgba, ok := img.(*image.NRGBA); ok {
		return PackDIB(nrgba)
	}
	bounds := img.Bounds()
	nrgba := image.NewNRGBA(bounds)
	draw.Draw(nrgba, bounds, img, bounds.Min, draw.Src)
	return PackDIB(nrgba)
}

type boundedPNG struct {
	data  bytes.Buffer
	limit int
}

func (p *boundedPNG) Write(data []byte) (int, error) {
	if len(data) > p.limit-p.data.Len() {
		return 0, errors.New("clipboard PNG exceeds size limit")
	}
	return p.data.Write(data)
}

func PNGFromDIB(raw []byte, maxBytes int) []byte {
	img := UnpackDIB(raw)
	if img == nil {
		return nil
	}
	out := boundedPNG{limit: maxBytes}
	if err := png.Encode(&out, img); err != nil {
		return nil
	}
	return out.data.Bytes()
}
