package hostagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"xdesk/server/internal/hostagent/wincom"

	"golang.org/x/sys/windows"
)

// ABI 2, 64-bit Windows. The shipping Host remains CGO-free. Resolve the
// complete interface before passing any D3D11 resource to the optional DLL.
type mediaConfig struct {
	width, height, fps, rate, gop, codec, chroma, hdr, intra, backend int32
	pool                                                              uintptr
}
type mediaCaps struct {
	name                                                 [64]byte
	codec, backend, width, height, fps, chroma, hdr, vbv int32
}
type mediaPacket struct {
	data     *byte
	size     uintptr
	pts      int64
	key, hdr int32
}
type d3dSource struct {
	gpu                                                  *desktopGPU
	handle                                               uintptr
	open, acquire, submit, request, bitrate, caps, close uintptr
	last                                                 time.Time
	settle                                               desktopSettleTracker
}

func (g *desktopGPU) streamD3D(ctx context.Context, track SampleWriter, fps int, rate *int) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(exe), "xdesk_media.dll")
	lib, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return err
	}
	defer windows.FreeLibrary(lib)
	src := d3dSource{gpu: g}
	var abi uintptr
	for name, dst := range map[string]*uintptr{
		"xdesk_media_abi_version": &abi, "xdesk_d3d11_open": &src.open,
		"xdesk_d3d11_acquire": &src.acquire, "xdesk_d3d11_submit": &src.submit,
		"xdesk_enc_request_keyframe": &src.request, "xdesk_enc_set_bitrate": &src.bitrate,
		"xdesk_enc_get_caps": &src.caps, "xdesk_enc_close": &src.close,
	} {
		*dst, err = windows.GetProcAddress(lib, name)
		if err != nil {
			return err
		}
	}
	ver, _, _ := syscall.SyscallN(abi)
	if int32(ver) != 2 || unsafe.Sizeof(mediaConfig{}) != 48 || unsafe.Sizeof(mediaCaps{}) != 96 || unsafe.Sizeof(mediaPacket{}) != 32 {
		return errors.New("unsupported xdesk_media ABI")
	}
	ctrl := controls(ctx)
	cfg := mediaConfig{width: int32(g.encW), height: int32(g.encH), fps: int32(fps), rate: int32(*rate), gop: int32(nativeGOPFrames(fps, 2))}
	codec := codecH264
	cw, _ := track.(CodecAwareSampleWriter)
	if ctrl.av1 {
		codec, cfg.codec = codecAV1, 2
	} else if g.hdr10 || cw != nil && cw.PreferHEVC() {
		codec, cfg.codec = codecHEVC, 1
		if g.hdr10 {
			cfg.hdr = 1
		}
	}
	switch g.desc.Vendor {
	case 0x10de:
		cfg.backend = 1
	case 0x1002:
		cfg.backend = 2
	case 0x8086:
		cfg.backend = 3
	default:
		return errors.New("D3D11 surface input requires NVENC, AMF or QSV")
	}
	src.handle, _, _ = syscall.SyscallN(src.open, uintptr(unsafe.Pointer(&cfg)), uintptr(unsafe.Pointer(g.dev)))
	if src.handle == 0 {
		return errors.New("D3D11 media open failed")
	}
	defer syscall.SyscallN(src.close, src.handle)
	return runMediaSession(ctx, track, &src, codec, fps, g.rotation, rate)
}

func (s *d3dSource) pipeline() string {
	var caps mediaCaps
	rc, _, _ := syscall.SyscallN(s.caps, s.handle, uintptr(unsafe.Pointer(&caps)))
	if int32(rc) != 0 {
		return ""
	}
	return "DXGI + D3D11 + xdesk_media (" + windows.ByteSliceToString(caps.name[:]) + ")"
}

func (s *d3dSource) retune(kbps int) bool {
	rc, _, _ := syscall.SyscallN(s.bitrate, s.handle, uintptr(kbps))
	return int32(rc) == 0
}

func (s *d3dSource) encode(pts int64, force bool) ([]byte, error) {
	g := s.gpu
	changed, err := g.acquire(0, g.serial == 0)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if !changed && g.serial == 0 || !s.settle.due(s.last, now, changed, force) {
		return nil, nil
	}
	if force {
		syscall.SyscallN(s.request, s.handle)
	}
	var tex *wincom.Object
	rc, _, _ := syscall.SyscallN(s.acquire, s.handle, uintptr(unsafe.Pointer(&tex)))
	if int32(rc) != 0 || tex == nil {
		return nil, errors.New("no D3D11 encoder surface")
	}
	if err := g.convertTexture(tex, 0); err != nil {
		return nil, err
	}
	s.last = now
	var pkt mediaPacket
	rc, _, _ = syscall.SyscallN(s.submit, s.handle, uintptr(pts), uintptr(unsafe.Pointer(&pkt)))
	if int32(rc) == -7 {
		return nil, nil
	}
	if int32(rc) != 0 || pkt.data == nil || pkt.size == 0 || pkt.size > 64<<20 {
		return nil, fmt.Errorf("invalid D3D11 packet (status %d)", int32(rc))
	}
	return append([]byte(nil), unsafe.Slice(pkt.data, int(pkt.size))...), nil
}

func mediaD3DEnabled(ctrl captureControl) bool {
	return os.Getenv("XDESK_MEDIA_D3D11") == "1" && !nativeWindowsCapture(ctrl.encoder) &&
		!ctrl.chroma444 && !ctrl.remoteCursor && !(ctrl.hdr10 && ctrl.av1)
}
