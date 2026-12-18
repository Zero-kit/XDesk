//go:build windows

package viewer

import (
	"fmt"
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

type dxgiSwapChainDesc1 struct {
	Width       uint32
	Height      uint32
	Format      uint32
	Stereo      int32
	SampleCount uint32
	SampleQual  uint32
	BufferUsage uint32
	BufferCount uint32
	Scaling     uint32
	SwapEffect  uint32
	AlphaMode   uint32
	Flags       uint32
}

type d3d11Texture2DDesc struct {
	Width          uint32
	Height         uint32
	MipLevels      uint32
	ArraySize      uint32
	Format         uint32
	SampleCount    uint32
	SampleQuality  uint32
	Usage          uint32
	BindFlags      uint32
	CPUAccessFlags uint32
	MiscFlags      uint32
}

type d3d11SRVDesc struct {
	Format        uint32
	ViewDimension uint32
	MostDetailed  uint32
	MipLevels     uint32
	_             [2]uint32
}

type d3d11SamplerDesc struct {
	Filter         uint32
	AddressU       uint32
	AddressV       uint32
	AddressW       uint32
	MipLODBias     float32
	MaxAnisotropy  uint32
	ComparisonFunc uint32
	BorderColor    [4]float32
	MinLOD         float32
	MaxLOD         float32
}

type d3d11BufferDesc struct {
	ByteWidth           uint32
	Usage               uint32
	BindFlags           uint32
	CPUAccessFlags      uint32
	MiscFlags           uint32
	StructureByteStride uint32
}

type d3d11Viewport struct {
	TopLeftX float32
	TopLeftY float32
	Width    float32
	Height   float32
	MinDepth float32
	MaxDepth float32
}

type d3d11Box struct {
	Left, Top, Front    uint32
	Right, Bottom, Back uint32
}

type mftRegisterTypeInfo struct {
	GuidMajorType guid
	GuidSubtype   guid
}

type mftOutputStreamInfo struct {
	DwFlags     uint32
	CbSize      uint32
	CbAlignment uint32
}

type mftOutputDataBuffer struct {
	DwStreamID uint32
	PSample    *comObj
	DwStatus   uint32
	PEvents    *comObj
}

type shaderParams struct {
	UVScaleX  float32
	UVScaleY  float32
	Rotation  float32 // 0, 1 (90), 2 (180), 3 (270)
	ColorMode float32 // 0: BT.709 video, 1: BT.601 video, 2: BT.709 full, 3: BT.601 full
}

const nv12HLSL = `
cbuffer Params : register(b0) {
    float2 uvScale;
    float rotation;
    float colorMode;
};

struct VSOut {
    float4 pos : SV_Position;
    float2 uv  : TEXCOORD0;
};

VSOut VSMain(uint id : SV_VertexID) {
    VSOut o;
    float2 uv = float2((id << 1) & 2, id & 2);
    o.pos = float4(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, 0.0, 1.0);
    o.uv = uv;
    return o;
}

Texture2D<float>  texY  : register(t0);
Texture2D<float2> texUV : register(t1);
SamplerState      samp  : register(s0);

float4 PSMain(VSOut i) : SV_Target {
    float2 uv = i.uv;
    if (rotation > 0.5 && rotation < 1.5) {
        uv = float2(uv.y, 1.0 - uv.x);
    } else if (rotation > 1.5 && rotation < 2.5) {
        uv = float2(1.0 - uv.x, 1.0 - uv.y);
    } else if (rotation > 2.5) {
        uv = float2(1.0 - uv.y, uv.x);
    }
    uv *= uvScale;
    float y = texY.Sample(samp, uv);
    float2 cbcr = texUV.Sample(samp, uv) - float2(0.5, 0.5);
    bool fullRange = (colorMode >= 1.5);
    bool bt601 = (colorMode > 0.5 && colorMode < 1.5) || (colorMode >= 2.5);
    float yf = fullRange ? y : 1.164383 * max(y - 0.062745, 0.0);
    float2 uvScaleC = fullRange ? float2(1.0, 1.0) : float2(1.138393, 1.138393);
    float cb = cbcr.x * uvScaleC.x;
    float cr = cbcr.y * uvScaleC.y;
    float r, g, b;
    if (bt601) {
        r = yf + 1.402000 * cr;
        g = yf - 0.344136 * cb - 0.714136 * cr;
        b = yf + 1.772000 * cb;
    } else {
        r = yf + 1.574800 * cr;
        g = yf - 0.187324 * cb - 0.468124 * cr;
        b = yf + 1.855600 * cb;
    }
    return float4(saturate(float3(r, g, b)), 1.0);
}
`

type encodedFrame struct {
	data   []byte
	isHEVC bool
}

type winRenderer struct {
	hwnd uintptr
	sess *Session

	frameCh  chan encodedFrame
	stopCh   chan struct{}
	doneCh   chan struct{}
	stopOnce sync.Once

	resizeMu sync.Mutex
	wantW    uint32
	wantH    uint32
	resized  bool

	rotation atomic.Int32
	videoW   atomic.Int32
	videoH   atomic.Int32

	// D3D11 resources (owned by render goroutine)
	dev       *comObj
	dc        *comObj
	swapChain *comObj
	rtv       *comObj
	dxgiMgr   *comObj
	vs        *comObj
	ps        *comObj
	sampler   *comObj
	cbuf      *comObj

	nv12Tex   *comObj
	srvY      *comObj
	srvUV     *comObj
	nv12W     uint32
	nv12H     uint32

	swTexY    *comObj
	swTexUV   *comObj
	swSrvY    *comObj
	swSrvUV   *comObj
	swW       uint32
	swH       uint32
	useSW     bool

	codedW    uint32
	codedH    uint32
	visW      uint32
	visH      uint32
	swapW     uint32
	swapH     uint32
	colorMode float32

	// Media Foundation decoder (owned by render goroutine)
	mft            *comObj
	mftEventGen    *comObj
	mftIsHEVC      bool
	mftIsAsync     bool
	asyncNeedInput int
	mftOutInfo     mftOutputStreamInfo
	awaitingIDR    bool
	lastKeyframeAt time.Time
	framePTS       int64
	presentedCount uint64
	decodeErrCount uint64
}

func newWinRenderer(hwnd uintptr, sess *Session, initW, initH uint32) *winRenderer {
	if initW == 0 {
		initW = 1280
	}
	if initH == 0 {
		initH = 800
	}
	r := &winRenderer{
		hwnd:        hwnd,
		sess:        sess,
		frameCh:     make(chan encodedFrame, 8),
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
		wantW:       initW,
		wantH:       initH,
		awaitingIDR: true,
	}
	go r.run()
	return r
}

func (r *winRenderer) enqueue(data []byte, isHEVC bool) {
	if len(data) == 0 {
		return
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case <-r.stopCh:
		return
	case r.frameCh <- encodedFrame{data: cp, isHEVC: isHEVC}:
	default:
		// Drop oldest queued frame to keep decode latency minimal.
		select {
		case <-r.frameCh:
		default:
		}
		select {
		case r.frameCh <- encodedFrame{data: cp, isHEVC: isHEVC}:
		default:
		}
	}
}

func (r *winRenderer) setSize(w, h uint32) {
	if w == 0 || h == 0 {
		return
	}
	r.resizeMu.Lock()
	r.wantW = w
	r.wantH = h
	r.resized = true
	r.resizeMu.Unlock()
}

func (r *winRenderer) setRotation(deg int) {
	norm := ((deg % 360) + 360) % 360
	if norm != 90 && norm != 180 && norm != 270 {
		norm = 0
	}
	r.rotation.Store(int32(norm))
}

func (r *winRenderer) stop() {
	r.stopOnce.Do(func() {
		close(r.stopCh)
	})
	<-r.doneCh
}

func (r *winRenderer) run() {
	defer close(r.doneCh)
	if unsafe.Sizeof(uintptr(0)) != 8 {
		log.Printf("[viewer/win] 64-bit Windows required")
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, 0)
	if err := checkHR("CoInitializeEx", hr); err != nil {
		log.Printf("[viewer/win] %v", err)
		return
	}
	defer procCoUninitialize.Call()

	hr, _, _ = procMFStartup.Call(0x00020070, 0)
	if err := checkHR("MFStartup", hr); err != nil {
		log.Printf("[viewer/win] %v", err)
		return
	}
	defer procMFShutdown.Call()

	if err := r.initD3D11(); err != nil {
		log.Printf("[viewer/win] D3D11 init failed: %v", err)
		return
	}
	defer r.releaseAll()

	r.clearBlack()

	resizeTick := time.NewTicker(30 * time.Millisecond)
	defer resizeTick.Stop()

	for {
		select {
		case <-r.stopCh:
			return
		case <-resizeTick.C:
			if r.applyPendingResize() && (r.nv12Tex != nil || r.swTexY != nil) {
				r.drawNV12()
			}
		case f := <-r.frameCh:
			r.applyPendingResize()
			r.handleFrame(f)
		}
	}
}

func (r *winRenderer) initD3D11() error {
	// D3D_DRIVER_TYPE_HARDWARE=1, D3D11_CREATE_DEVICE_BGRA_SUPPORT=0x20 | VIDEO_SUPPORT=0x800
	flags := uint32(0x820)
	hr, _, _ := procD3D11CreateDevice.Call(
		0, 1, 0, uintptr(flags), 0, 0, 7,
		uintptr(unsafe.Pointer(&r.dev)), 0, uintptr(unsafe.Pointer(&r.dc)),
	)
	if int32(hr) < 0 {
		// Retry without VIDEO_SUPPORT if driver rejects it.
		hr, _, _ = procD3D11CreateDevice.Call(
			0, 1, 0, 0x20, 0, 0, 7,
			uintptr(unsafe.Pointer(&r.dev)), 0, uintptr(unsafe.Pointer(&r.dc)),
		)
	}
	if err := checkHR("D3D11CreateDevice", hr); err != nil {
		return err
	}

	if mt, err := r.dev.queryInterface(&iidMultithread); err == nil {
		mt.call(5, 1) // SetMultithreadProtected(TRUE)
		mt.release()
	}

	var token uint32
	hr, _, _ = procMFCreateDXGIManager.Call(uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&r.dxgiMgr)))
	if checkHR("MFCreateDXGIDeviceManager", hr) == nil && r.dxgiMgr != nil {
		_ = r.dxgiMgr.invoke("ResetDevice", 7, r.dev, token)
	}

	dxgiDev, err := r.dev.queryInterface(&iidIDXGIDevice)
	if err != nil {
		return err
	}
	defer dxgiDev.release()

	adapter, err := dxgiDev.object("GetAdapter", 7)
	if err != nil {
		return err
	}
	defer adapter.release()

	factory, err := adapter.object("GetParent(IDXGIFactory2)", 6, unsafe.Pointer(&iidIDXGIFactory2))
	if err != nil {
		return err
	}
	defer factory.release()

	r.resizeMu.Lock()
	w, h := r.wantW, r.wantH
	r.resized = false
	r.resizeMu.Unlock()

	desc := dxgiSwapChainDesc1{
		Width:       w,
		Height:      h,
		Format:      87, // DXGI_FORMAT_B8G8R8A8_UNORM
		SampleCount: 1,
		BufferUsage: 0x20, // DXGI_USAGE_RENDER_TARGET_OUTPUT
		BufferCount: 2,
		Scaling:     0, // DXGI_SCALING_STRETCH
		SwapEffect:  4, // DXGI_SWAP_EFFECT_FLIP_DISCARD
		AlphaMode:   3, // DXGI_ALPHA_MODE_IGNORE
	}
	r.swapChain, err = factory.object("CreateSwapChainForHwnd", 15, r.dev, r.hwnd, unsafe.Pointer(&desc), 0, 0)
	if err != nil {
		return err
	}
	r.swapW, r.swapH = w, h

	if err := r.createRTV(); err != nil {
		return err
	}
	return r.initShaders()
}

func (r *winRenderer) createRTV() error {
	if r.rtv != nil {
		r.rtv.release()
		r.rtv = nil
	}
	bb, err := r.swapChain.object("GetBuffer", 9, uint32(0), unsafe.Pointer(&iidID3D11Texture2))
	if err != nil {
		return err
	}
	defer bb.release()
	r.rtv, err = r.dev.object("CreateRenderTargetView", 9, bb, 0)
	return err
}

func compileHLSL(entry, target string) (*comObj, error) {
	src := []byte(nv12HLSL)
	ep := append([]byte(entry), 0)
	tg := append([]byte(target), 0)
	var blob, errBlob *comObj
	hr, _, _ := procD3DCompile.Call(
		uintptr(unsafe.Pointer(&src[0])),
		uintptr(len(src)),
		0, 0, 0,
		uintptr(unsafe.Pointer(&ep[0])),
		uintptr(unsafe.Pointer(&tg[0])),
		0, 0,
		uintptr(unsafe.Pointer(&blob)),
		uintptr(unsafe.Pointer(&errBlob)),
	)
	if errBlob != nil {
		errBlob.release()
	}
	if err := checkHR("D3DCompile("+entry+")", hr); err != nil {
		return nil, err
	}
	return blob, nil
}

func (r *winRenderer) initShaders() error {
	vsBlob, err := compileHLSL("VSMain", "vs_5_0")
	if err != nil {
		return err
	}
	defer vsBlob.release()
	vsPtr := vsBlob.call(3)
	vsLen := vsBlob.call(4)
	r.vs, err = r.dev.object("CreateVertexShader", 12, vsPtr, vsLen, 0)
	if err != nil {
		return err
	}

	psBlob, err := compileHLSL("PSMain", "ps_5_0")
	if err != nil {
		return err
	}
	defer psBlob.release()
	psPtr := psBlob.call(3)
	psLen := psBlob.call(4)
	r.ps, err = r.dev.object("CreatePixelShader", 15, psPtr, psLen, 0)
	if err != nil {
		return err
	}

	sampDesc := d3d11SamplerDesc{
		Filter:         0x15, // MIN_MAG_MIP_LINEAR
		AddressU:       3,    // CLAMP
		AddressV:       3,
		AddressW:       3,
		MaxAnisotropy:  1,
		ComparisonFunc: 1,
		MaxLOD:         3.402823466e+38,
	}
	r.sampler, err = r.dev.object("CreateSamplerState", 23, unsafe.Pointer(&sampDesc))
	if err != nil {
		return err
	}

	cbDesc := d3d11BufferDesc{
		ByteWidth: 16,
		Usage:     0,
		BindFlags: 4, // D3D11_BIND_CONSTANT_BUFFER
	}
	r.cbuf, err = r.dev.object("CreateBuffer", 3, unsafe.Pointer(&cbDesc), 0)
	return err
}

func (r *winRenderer) applyPendingResize() bool {
	r.resizeMu.Lock()
	if !r.resized {
		r.resizeMu.Unlock()
		return false
	}
	w, h := r.wantW, r.wantH
	r.resized = false
	r.resizeMu.Unlock()

	if w == 0 || h == 0 || (w == r.swapW && h == r.swapH) || r.swapChain == nil {
		return false
	}
	if r.rtv != nil {
		r.rtv.release()
		r.rtv = nil
	}
	// Unbind RTVs before ResizeBuffers.
	var nullRTV uintptr
	r.dc.call(33, 1, unsafe.Pointer(&nullRTV), 0)
	if err := r.swapChain.invoke("ResizeBuffers", 13, uint32(2), w, h, uint32(87), uint32(0)); err != nil {
		return false
	}
	if err := r.createRTV(); err != nil {
		return false
	}
	r.swapW, r.swapH = w, h
	return true
}

func (r *winRenderer) ensureNV12Texture(w, h uint32) error {
	if r.nv12Tex != nil && r.nv12W == w && r.nv12H == h {
		return nil
	}
	r.releaseNV12()
	desc := d3d11Texture2DDesc{
		Width:       w,
		Height:      h,
		MipLevels:   1,
		ArraySize:   1,
		Format:      103, // DXGI_FORMAT_NV12
		SampleCount: 1,
		Usage:       0, // DEFAULT
		BindFlags:   8, // SHADER_RESOURCE
	}
	var err error
	r.nv12Tex, err = r.dev.object("CreateTexture2D(NV12)", 5, unsafe.Pointer(&desc), 0)
	if err != nil {
		return err
	}
	yDesc := d3d11SRVDesc{Format: 61, ViewDimension: 4, MipLevels: 1}  // R8_UNORM
	uvDesc := d3d11SRVDesc{Format: 49, ViewDimension: 4, MipLevels: 1} // R8G8_UNORM
	r.srvY, err = r.dev.object("CreateSRV(Y)", 7, r.nv12Tex, unsafe.Pointer(&yDesc))
	if err != nil {
		r.releaseNV12()
		return err
	}
	r.srvUV, err = r.dev.object("CreateSRV(UV)", 7, r.nv12Tex, unsafe.Pointer(&uvDesc))
	if err != nil {
		r.releaseNV12()
		return err
	}
	r.nv12W, r.nv12H = w, h
	if r.visW == 0 || r.visW > w {
		r.visW = w
	}
	if r.visH == 0 || r.visH > h {
		r.visH = h
	}
	return nil
}

func (r *winRenderer) clearBlack() {
	if r.rtv == nil || r.swapChain == nil {
		return
	}
	bg := [4]float32{0.027, 0.035, 0.055, 1.0}
	r.dc.call(50, r.rtv, unsafe.Pointer(&bg[0]))
	r.swapChain.call(8, 0, 0)
}

func (r *winRenderer) drawNV12() {
	srvY, srvUV := r.srvY, r.srvUV
	texW, texH := r.nv12W, r.nv12H
	if r.useSW {
		srvY, srvUV = r.swSrvY, r.swSrvUV
		texW, texH = r.swW, r.swH
	}
	if r.rtv == nil || srvY == nil || srvUV == nil || texW == 0 || texH == 0 || r.swapW == 0 || r.swapH == 0 {
		return
	}
	bg := [4]float32{0.027, 0.035, 0.055, 1.0}
	r.dc.call(50, r.rtv, unsafe.Pointer(&bg[0]))

	rtvs := [1]*comObj{r.rtv}
	r.dc.call(33, 1, unsafe.Pointer(&rtvs[0]), 0)

	rot := int(r.rotation.Load())
	swap := rot == 90 || rot == 270
	visW := float64(r.visW)
	visH := float64(r.visH)
	if visW <= 0 || visW > float64(texW) {
		visW = float64(texW)
	}
	if visH <= 0 || visH > float64(texH) {
		visH = float64(texH)
	}
	dispW, dispH := visW, visH
	if swap {
		dispW, dispH = visH, visW
	}
	vp := d3d11Viewport{Width: float32(r.swapW), Height: float32(r.swapH), MaxDepth: 1.0}
	if dispW > 0 && dispH > 0 {
		viewRatio := float64(r.swapW) / float64(r.swapH)
		vidRatio := dispW / dispH
		if viewRatio > vidRatio {
			w := float64(r.swapH) * vidRatio
			vp.TopLeftX = float32((float64(r.swapW) - w) * 0.5)
			vp.Width = float32(w)
		} else {
			h := float64(r.swapW) / vidRatio
			vp.TopLeftY = float32((float64(r.swapH) - h) * 0.5)
			vp.Height = float32(h)
		}
	}
	r.dc.call(44, 1, unsafe.Pointer(&vp))

	params := shaderParams{
		UVScaleX:  float32(visW / float64(texW)),
		UVScaleY:  float32(visH / float64(texH)),
		Rotation:  float32(rot / 90),
		ColorMode: r.colorMode,
	}
	r.dc.call(48, r.cbuf, 0, 0, unsafe.Pointer(&params), 0, 0)

	srvs := [2]*comObj{srvY, srvUV}
	samps := [1]*comObj{r.sampler}
	cbs := [1]*comObj{r.cbuf}
	r.dc.call(17, 0)                               // IASetInputLayout(nil)
	r.dc.call(24, 4)                               // PRIMITIVE_TOPOLOGY_TRIANGLELIST
	r.dc.call(11, r.vs, 0, 0)                      // VSSetShader
	r.dc.call(9, r.ps, 0, 0)                       // PSSetShader
	r.dc.call(16, 0, 1, unsafe.Pointer(&cbs[0]))   // PSSetConstantBuffers
	r.dc.call(8, 0, 2, unsafe.Pointer(&srvs[0]))   // PSSetShaderResources
	r.dc.call(10, 0, 1, unsafe.Pointer(&samps[0])) // PSSetSamplers
	r.dc.call(13, 3, 0)                            // Draw fullscreen triangle

	// Unbind SRVs so the NV12 texture can be safely updated on the next frame.
	var nullSRVs [2]uintptr
	r.dc.call(8, 0, 2, unsafe.Pointer(&nullSRVs[0]))

	r.swapChain.call(8, 0, 0)
	if r.sess != nil {
		r.sess.presented()
	}
}

func annexBHasIDR(data []byte, isHEVC bool) bool {
	n := len(data)
	for i := 0; i+3 < n; i++ {
		sc := 0
		if data[i] == 0 && data[i+1] == 0 {
			if data[i+2] == 1 {
				sc = 3
			} else if i+4 < n && data[i+2] == 0 && data[i+3] == 1 {
				sc = 4
			}
		}
		if sc > 0 && i+sc < n {
			b := data[i+sc]
			if isHEVC {
				nt := (b >> 1) & 0x3F
				if nt >= 16 && nt <= 21 {
					return true
				}
			} else {
				if b&0x1F == 5 {
					return true
				}
			}
			i += sc
		}
	}
	return false
}

func (r *winRenderer) handleFrame(f encodedFrame) {
	if r.mft == nil || r.mftIsHEVC != f.isHEVC {
		r.releaseMFT()
		if err := r.initMFT(f.isHEVC); err != nil {
			log.Printf("[viewer/win] initMFT(hevc=%v) failed: %v", f.isHEVC, err)
			if f.isHEVC && r.sess != nil && time.Since(r.lastKeyframeAt) >= 2*time.Second {
				r.lastKeyframeAt = time.Now()
				log.Printf("[viewer/win] HEVC decoder unavailable; requesting host fallback to H.264")
				r.sess.PreferH264()
			}
			return
		}
		r.awaitingIDR = true
	}
	if r.awaitingIDR {
		if !annexBHasIDR(f.data, f.isHEVC) {
			if time.Since(r.lastKeyframeAt) >= 350*time.Millisecond {
				r.lastKeyframeAt = time.Now()
				if r.sess != nil {
					r.sess.RequestKeyframe()
				}
			}
			return
		}
		r.awaitingIDR = false
	}

	if err := r.feedMFT(f.data); err != nil {
		if r.decodeErrCount < 8 {
			r.decodeErrCount++
			log.Printf("[viewer/win] feedMFT(hevc=%v, async=%v, len=%d) failed: %v", f.isHEVC, r.mftIsAsync, len(f.data), err)
		}
		r.releaseMFT()
		r.awaitingIDR = true
		if r.sess != nil {
			r.sess.RequestKeyframe()
		}
		return
	}
	if r.mftIsAsync {
		r.pumpAsyncEvents(false)
	} else {
		r.drainMFT()
	}
}

func (r *winRenderer) initMFT(isHEVC bool) error {
	var mft *comObj
	if !isHEVC {
		hr, _, _ := procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidCMSH264DecoderMFT)),
			0,
			1, // CLSCTX_INPROC_SERVER
			uintptr(unsafe.Pointer(&iidIMFTransform)),
			uintptr(unsafe.Pointer(&mft)),
		)
		if checkHR("CoCreateInstance(CMSH264DecoderMFT)", hr) != nil {
			mft = nil
		}
	}
	if mft == nil {
		var err error
		mft, err = enumerateVideoDecoderMFT(isHEVC)
		if err != nil {
			return err
		}
	}

	isAsync := false
	d3dSet := false
	if attr, err := mft.object("GetAttributes", 8); err == nil {
		var asyncFlag uint32
		if int32(attr.call(7, unsafe.Pointer(&mfTransformAsync), unsafe.Pointer(&asyncFlag))) >= 0 && asyncFlag != 0 {
			isAsync = true
			attr.call(21, unsafe.Pointer(&mfTransformAsyncUnlock), 1)
		}
		attr.call(21, unsafe.Pointer(&mfLowLatency), 1)
		attr.call(21, unsafe.Pointer(&codecAPILowLatencyMode), 1)
		var aware uint32
		if r.dxgiMgr != nil && int32(attr.call(7, unsafe.Pointer(&mfSAD3D11Aware), unsafe.Pointer(&aware))) >= 0 && aware != 0 {
			if mft.invoke("MFT_MESSAGE_SET_D3D_MANAGER", 23, 2, r.dxgiMgr) == nil {
				d3dSet = true
			}
		}
		attr.release()
	}

	var evGen *comObj
	if isAsync {
		var err error
		evGen, err = mft.queryInterface(&iidIMFMediaEventGen)
		if err != nil {
			mft.release()
			return fmt.Errorf("async MFT missing IMFMediaEventGenerator: %w", err)
		}
	}

	inType, err := makeMFVideoType(isHEVC)
	if err != nil {
		if evGen != nil {
			evGen.release()
		}
		mft.release()
		return err
	}
	err = mft.invoke("SetInputType", 15, 0, inType, 0)
	inType.release()
	if err != nil {
		if evGen != nil {
			evGen.release()
		}
		mft.release()
		return err
	}

	if err := selectNV12Output(mft); err != nil {
		if evGen != nil {
			evGen.release()
		}
		mft.release()
		return err
	}
	_ = mft.invoke("BeginStreaming", 23, 0x10000000, 0)
	_ = mft.invoke("StartOfStream", 23, 0x10000003, 0)
	_ = mft.invoke("GetOutputStreamInfo", 7, 0, unsafe.Pointer(&r.mftOutInfo))
	r.updateOutputDimensions(mft)

	r.mft = mft
	r.mftEventGen = evGen
	r.mftIsHEVC = isHEVC
	r.mftIsAsync = isAsync
	r.asyncNeedInput = 0
	log.Printf("[viewer/win] MFT ready (hevc=%v, async=%v, d3d11=%v, outFlags=0x%x)", isHEVC, isAsync, d3dSet, r.mftOutInfo.DwFlags)
	return nil
}

func enumerateVideoDecoderMFT(isHEVC bool) (*comObj, error) {
	subtype := mfVideoFormatH264
	if isHEVC {
		subtype = mfVideoFormatHEVC
	}
	in := mftRegisterTypeInfo{mfMediaTypeVideo, subtype}
	out := mftRegisterTypeInfo{mfMediaTypeVideo, mfVideoFormatNV12}
	// Prefer synchronous MFTs first; fall back to async/hardware MFTs (e.g. HEVC Video Extension).
	flagOrder := []uint32{
		1 | 4 | 0x40,     // SYNCMFT | HARDWARE | SORTANDFILTER
		1 | 2 | 4 | 0x40, // SYNCMFT | ASYNCMFT | HARDWARE | SORTANDFILTER
	}
	var lastErr error
	for _, flags := range flagOrder {
		var list **comObj
		var n uint32
		hr, _, _ := procMFTEnum2.Call(
			uintptr(unsafe.Pointer(&mfCategoryVideoDecoder)),
			uintptr(flags),
			uintptr(unsafe.Pointer(&in)),
			uintptr(unsafe.Pointer(&out)),
			0,
			uintptr(unsafe.Pointer(&list)),
			uintptr(unsafe.Pointer(&n)),
		)
		if err := checkHR("MFTEnum2(decoder)", hr); err != nil {
			lastErr = err
			continue
		}
		if list != nil {
			cands := unsafe.Slice(list, n)
			var activated *comObj
			for _, a := range cands {
				if activated == nil {
					if mft, err := a.object("ActivateObject", 33, unsafe.Pointer(&iidIMFTransform)); err == nil {
						activated = mft
					}
				}
				a.release()
			}
			procCoTaskMemFree.Call(uintptr(unsafe.Pointer(list)))
			if activated != nil {
				return activated, nil
			}
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("no MediaFoundation decoder MFT found (hevc=%v)", isHEVC)
}

func makeMFVideoType(isHEVC bool) (*comObj, error) {
	var mt *comObj
	hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt)))
	if err := checkHR("MFCreateMediaType", hr); err != nil {
		return nil, err
	}
	subtype := mfVideoFormatH264
	if isHEVC {
		subtype = mfVideoFormatHEVC
	}
	mt.call(24, unsafe.Pointer(&mfMtMajorType), unsafe.Pointer(&mfMediaTypeVideo))
	mt.call(24, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&subtype))
	mt.call(22, unsafe.Pointer(&mfMtFrameSize), uint64(1920)<<32|uint64(1080)) // Initial hint; decoder updates via STREAM_CHANGE
	mt.call(21, unsafe.Pointer(&mfMtInterlaceMode), 2)                        // Progressive
	return mt, nil
}

func selectNV12Output(mft *comObj) error {
	for i := uint32(0); i < 32; i++ {
		mt, err := mft.object("GetOutputAvailableType", 14, uint32(0), i)
		if err != nil {
			break
		}
		var sub guid
		hr := mt.call(10, unsafe.Pointer(&mfMtSubtype), unsafe.Pointer(&sub)) // GetGUID = slot 10
		if int32(hr) >= 0 && sub == mfVideoFormatNV12 {
			err = mft.invoke("SetOutputType(NV12)", 16, uint32(0), mt, uint32(0))
			mt.release()
			return err
		}
		mt.release()
	}
	return fmt.Errorf("decoder MFT does not expose NV12 output")
}

func (r *winRenderer) updateOutputDimensions(mft *comObj) {
	mt, err := mft.object("GetOutputCurrentType", 18, uint32(0))
	if err != nil {
		return
	}
	defer mt.release()

	var packed uint64
	if int32(mt.call(8, unsafe.Pointer(&mfMtFrameSize), unsafe.Pointer(&packed))) >= 0 && packed != 0 {
		w := uint32(packed >> 32)
		h := uint32(packed & 0xffffffff)
		if w > 0 && h > 0 {
			r.codedW, r.codedH = w, h
			r.visW, r.visH = w, h
		}
	}
	// Check MF_MT_MINIMUM_DISPLAY_APERTURE (MFVideoArea = 16 bytes: OffsetX[4], OffsetY[4], cx[4], cy[4]).
	var area [4]int32
	var cb uint32
	if int32(mt.call(15, unsafe.Pointer(&mfMtMinDisplayAperture), unsafe.Pointer(&area[0]), uint32(16), unsafe.Pointer(&cb))) >= 0 && cb == 16 {
		if area[2] > 0 && area[3] > 0 {
			r.visW, r.visH = uint32(area[2]), uint32(area[3])
		}
	}
	if r.visW > 0 && r.visH > 0 {
		r.videoW.Store(int32(r.visW))
		r.videoH.Store(int32(r.visH))
	}
	// Detect YUV transfer matrix (BT.709=1, BT.601=2) and nominal range (Full=1, Video=2).
	var matrix, nomRange uint32
	isBT601 := int32(mt.call(7, unsafe.Pointer(&mfMtYUVMatrix), unsafe.Pointer(&matrix))) >= 0 && matrix == 2
	isFull := int32(mt.call(7, unsafe.Pointer(&mfMtNominalRange), unsafe.Pointer(&nomRange))) >= 0 && nomRange == 1
	cm := float32(0)
	if isBT601 {
		cm += 1
	}
	if isFull {
		cm += 2
	}
	r.colorMode = cm
}

func (r *winRenderer) pumpAsyncEvents(waitNeedInput bool) {
	if r.mftEventGen == nil {
		return
	}
	const (
		mfEventFlagNoWait  = uint32(1)
		meTransformNeedIn  = uint32(601) // METransformNeedInput (METransformUnknown=600)
		meTransformHaveOut = uint32(602) // METransformHaveOutput
		mfENoEventsAvail   = uint32(0xc00d3e80)
	)
	deadline := time.Now().Add(60 * time.Millisecond)
	for i := 0; i < 64; i++ {
		var ev *comObj
		hr := r.mftEventGen.call(3, mfEventFlagNoWait, unsafe.Pointer(&ev)) // IMFMediaEventGenerator::GetEvent(NO_WAIT)
		if uint32(hr) == mfENoEventsAvail {
			if !waitNeedInput || r.asyncNeedInput > 0 || time.Now().After(deadline) {
				return
			}
			select {
			case <-r.stopCh:
				return
			case <-time.After(time.Millisecond):
			}
			continue
		}
		if int32(hr) < 0 || ev == nil {
			return
		}
		var evType uint32
		_ = ev.call(33, unsafe.Pointer(&evType)) // IMFMediaEvent::GetType
		ev.release()
		switch evType {
		case meTransformNeedIn:
			r.asyncNeedInput++
			if waitNeedInput {
				return
			}
		case meTransformHaveOut:
			r.drainMFTOnce()
		}
	}
}

func (r *winRenderer) feedMFT(annexB []byte) error {
	if r.mftIsAsync {
		r.pumpAsyncEvents(true)
		if r.asyncNeedInput <= 0 {
			return fmt.Errorf("async MFT did not emit METransformNeedInput")
		}
		r.asyncNeedInput--
	}

	var sample, buf *comObj
	hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample)))
	if err := checkHR("MFCreateSample", hr); err != nil {
		return err
	}
	defer sample.release()

	hr, _, _ = procMFCreateMemoryBuffer.Call(uintptr(len(annexB)), uintptr(unsafe.Pointer(&buf)))
	if err := checkHR("MFCreateMemoryBuffer", hr); err != nil {
		return err
	}
	defer buf.release()

	var ptr *byte
	if err := buf.invoke("Lock", 3, unsafe.Pointer(&ptr), 0, 0); err != nil {
		return err
	}
	copy(unsafe.Slice(ptr, len(annexB)), annexB)
	buf.call(4) // Unlock
	if err := buf.invoke("SetCurrentLength", 6, uint32(len(annexB))); err != nil {
		return err
	}
	if err := sample.invoke("AddBuffer", 42, buf); err != nil {
		return err
	}
	sample.call(36, r.framePTS)
	sample.call(38, int64(166667))
	r.framePTS += 166667

	hr = r.mft.call(24, uint32(0), sample, uint32(0))
	if uint32(hr) == 0xc00d36b5 && !r.mftIsAsync { // MF_E_NOTACCEPTING
		r.drainMFT()
		hr = r.mft.call(24, uint32(0), sample, uint32(0))
	}
	return checkHR("ProcessInput", hr)
}

func (r *winRenderer) drainMFT() {
	for i := 0; i < 8; i++ {
		if !r.drainMFTOnce() {
			return
		}
	}
}

func (r *winRenderer) drainMFTOnce() bool {
	var out mftOutputDataBuffer
	var allocSample *comObj
	if r.mftOutInfo.DwFlags&0x300 == 0 {
		size := r.mftOutInfo.CbSize
		if size < 4<<20 {
			size = 4 << 20
		}
		var s, b *comObj
		if hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&s))); int32(hr) < 0 || s == nil {
			return false
		}
		if hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(size), uintptr(unsafe.Pointer(&b))); int32(hr) < 0 || b == nil {
			s.release()
			return false
		}
		s.call(42, b)
		b.release()
		out.PSample = s
		allocSample = s
	}

	var status uint32
	hr := r.mft.call(25, uint32(0), uint32(1), unsafe.Pointer(&out), unsafe.Pointer(&status))
	if out.PEvents != nil {
		out.PEvents.release()
	}

	switch uint32(hr) {
	case 0xc00d6d72: // MF_E_TRANSFORM_NEED_MORE_INPUT
		if allocSample != nil {
			allocSample.release()
		}
		return false
	case 0xc00d6d61: // MF_E_TRANSFORM_STREAM_CHANGE
		if allocSample != nil {
			allocSample.release()
		}
		if err := selectNV12Output(r.mft); err != nil {
			log.Printf("[viewer/win] STREAM_CHANGE selectNV12Output failed: %v", err)
			return false
		}
		_ = r.mft.invoke("GetOutputStreamInfo", 7, 0, unsafe.Pointer(&r.mftOutInfo))
		r.updateOutputDimensions(r.mft)
		// For async MFT, a single METransformHaveOutput can signal stream change before the actual sample.
		if r.mftIsAsync {
			return r.drainMFTOnce()
		}
		return true
	}

	if int32(hr) < 0 {
		if allocSample != nil {
			allocSample.release()
		}
		if r.decodeErrCount < 8 {
			r.decodeErrCount++
			log.Printf("[viewer/win] ProcessOutput failed: HRESULT=0x%08x", uint32(hr))
		}
		return false
	}
	if out.PSample != nil {
		r.presentSample(out.PSample)
		out.PSample.release()
	} else if allocSample != nil {
		allocSample.release()
	}
	return true
}

func (r *winRenderer) presentSample(sample *comObj) {
	buf, err := sample.object("GetBufferByIndex", 40, uint32(0))
	if err != nil {
		return
	}
	defer buf.release()

	// Fast GPU path: zero-copy D3D11 NV12 texture from DXVA decoder.
	if dxgiBuf, err := buf.queryInterface(&iidIMFDXGIBuffer); err == nil {
		defer dxgiBuf.release()
		if tex, err := dxgiBuf.object("GetResource", 3, unsafe.Pointer(&iidID3D11Texture2)); err == nil {
			defer tex.release()
			var subIdx uint32
			_ = dxgiBuf.invoke("GetSubresourceIndex", 4, unsafe.Pointer(&subIdx))
			var desc d3d11Texture2DDesc
			tex.call(10, unsafe.Pointer(&desc))
			if desc.Format == 103 && desc.Width > 0 && desc.Height > 0 {
				if r.ensureNV12Texture(desc.Width, desc.Height) == nil {
					box := d3d11Box{Right: desc.Width, Bottom: desc.Height, Back: 1}
					r.dc.call(46, r.nv12Tex, uint32(0), uint32(0), uint32(0), uint32(0), tex, subIdx, unsafe.Pointer(&box))
					r.useSW = false
					if r.presentedCount == 0 {
						log.Printf("[viewer/win] first frame presented via D3D11 GPU NV12 (%dx%d)", desc.Width, desc.Height)
					}
					r.presentedCount++
					r.drawNV12()
					return
				}
			}
		}
	}

	// Software / system-memory NV12 fallback path using dynamic R8 + R8G8 textures (pitch-safe).
	w, h := r.codedW, r.codedH
	if w == 0 || h == 0 {
		w, h = r.visW, r.visH
	}
	if w == 0 || h == 0 {
		return
	}
	var ptr *byte
	var curLen uint32
	if err := buf.invoke("Lock", 3, unsafe.Pointer(&ptr), 0, unsafe.Pointer(&curLen)); err != nil {
		return
	}
	defer buf.call(4)
	if ptr == nil || curLen < w*h*3/2 {
		return
	}
	if r.ensureSWTextures(w, h) != nil {
		return
	}
	src := unsafe.Slice(ptr, curLen)
	type mappedSubresource struct {
		Data       *byte
		RowPitch   uint32
		DepthPitch uint32
	}
	var mp mappedSubresource
	// Map Y plane (D3D11_MAP_WRITE_DISCARD = 4)
	if int32(r.dc.call(14, r.swTexY, uint32(0), uint32(4), uint32(0), unsafe.Pointer(&mp))) >= 0 && mp.Data != nil {
		dst := unsafe.Slice(mp.Data, uint64(mp.RowPitch)*uint64(h))
		for row := uint32(0); row < h; row++ {
			copy(dst[row*mp.RowPitch:row*mp.RowPitch+w], src[row*w:(row+1)*w])
		}
		r.dc.call(15, r.swTexY, uint32(0))
	}
	// Map UV plane
	uvH := h / 2
	uvOff := w * h
	if int32(r.dc.call(14, r.swTexUV, uint32(0), uint32(4), uint32(0), unsafe.Pointer(&mp))) >= 0 && mp.Data != nil {
		dst := unsafe.Slice(mp.Data, uint64(mp.RowPitch)*uint64(uvH))
		for row := uint32(0); row < uvH; row++ {
			copy(dst[row*mp.RowPitch:row*mp.RowPitch+w], src[uvOff+row*w:uvOff+(row+1)*w])
		}
		r.dc.call(15, r.swTexUV, uint32(0))
	}
	r.useSW = true
	r.drawNV12()
}

func (r *winRenderer) ensureSWTextures(w, h uint32) error {
	if r.swTexY != nil && r.swTexUV != nil && r.swW == w && r.swH == h {
		return nil
	}
	r.releaseSW()
	yDesc := d3d11Texture2DDesc{
		Width: w, Height: h, MipLevels: 1, ArraySize: 1,
		Format: 61, SampleCount: 1, Usage: 2, BindFlags: 8, CPUAccessFlags: 0x10000, // DYNAMIC | SRV | WRITE
	}
	uvDesc := d3d11Texture2DDesc{
		Width: w / 2, Height: h / 2, MipLevels: 1, ArraySize: 1,
		Format: 49, SampleCount: 1, Usage: 2, BindFlags: 8, CPUAccessFlags: 0x10000,
	}
	var err error
	r.swTexY, err = r.dev.object("CreateTexture2D(SW_Y)", 5, unsafe.Pointer(&yDesc), 0)
	if err != nil {
		return err
	}
	r.swTexUV, err = r.dev.object("CreateTexture2D(SW_UV)", 5, unsafe.Pointer(&uvDesc), 0)
	if err != nil {
		r.releaseSW()
		return err
	}
	ySRV := d3d11SRVDesc{Format: 61, ViewDimension: 4, MipLevels: 1}
	uvSRV := d3d11SRVDesc{Format: 49, ViewDimension: 4, MipLevels: 1}
	r.swSrvY, err = r.dev.object("CreateSRV(SW_Y)", 7, r.swTexY, unsafe.Pointer(&ySRV))
	if err != nil {
		r.releaseSW()
		return err
	}
	r.swSrvUV, err = r.dev.object("CreateSRV(SW_UV)", 7, r.swTexUV, unsafe.Pointer(&uvSRV))
	if err != nil {
		r.releaseSW()
		return err
	}
	r.swW, r.swH = w, h
	return nil
}

func (r *winRenderer) releaseSW() {
	if r.swSrvY != nil {
		r.swSrvY.release()
		r.swSrvY = nil
	}
	if r.swSrvUV != nil {
		r.swSrvUV.release()
		r.swSrvUV = nil
	}
	if r.swTexY != nil {
		r.swTexY.release()
		r.swTexY = nil
	}
	if r.swTexUV != nil {
		r.swTexUV.release()
		r.swTexUV = nil
	}
}

func (r *winRenderer) releaseNV12() {
	if r.srvY != nil {
		r.srvY.release()
		r.srvY = nil
	}
	if r.srvUV != nil {
		r.srvUV.release()
		r.srvUV = nil
	}
	if r.nv12Tex != nil {
		r.nv12Tex.release()
		r.nv12Tex = nil
	}
}

func (r *winRenderer) releaseMFT() {
	if r.mftEventGen != nil {
		r.mftEventGen.release()
		r.mftEventGen = nil
	}
	if r.mft != nil {
		r.mft.release()
		r.mft = nil
	}
	r.mftIsAsync = false
	r.asyncNeedInput = 0
}

func (r *winRenderer) releaseAll() {
	r.releaseMFT()
	r.releaseNV12()
	r.releaseSW()
	if r.cbuf != nil {
		r.cbuf.release()
		r.cbuf = nil
	}
	if r.sampler != nil {
		r.sampler.release()
		r.sampler = nil
	}
	if r.ps != nil {
		r.ps.release()
		r.ps = nil
	}
	if r.vs != nil {
		r.vs.release()
		r.vs = nil
	}
	if r.rtv != nil {
		r.rtv.release()
		r.rtv = nil
	}
	if r.swapChain != nil {
		r.swapChain.release()
		r.swapChain = nil
	}
	if r.dxgiMgr != nil {
		r.dxgiMgr.release()
		r.dxgiMgr = nil
	}
	if r.dc != nil {
		r.dc.release()
		r.dc = nil
	}
	if r.dev != nil {
		r.dev.release()
		r.dev = nil
	}
}
