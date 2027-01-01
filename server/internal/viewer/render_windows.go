//go:build windows

package viewer

import (
	"log"
	"unsafe"

	"xdesk/server/internal/viewer/viewport"
	"xdesk/server/internal/wincom"
	"xdesk/server/internal/winvideo"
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

type shaderParams struct {
	UVScaleX                         float32
	UVScaleY                         float32
	Rotation                         float32 // 0, 1 (90), 2 (180), 3 (270)
	ColorMode                        float32 // 0: BT.709 video, 1: BT.601 video, 2: BT.709 full, 3: BT.601 full
	TexelX, TexelY, Sharpen, padding float32
}

const nv12HLSL = `
cbuffer Params : register(b0) {
    float2 uvScale;
    float rotation;
    float colorMode;
    float2 texel;
    float sharpen;
    float padding;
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

Texture2D<float>  texY    : register(t0);
Texture2D<float2> texUV   : register(t1);
Texture2D<float4> texAYUV : register(t2);
SamplerState      samp    : register(s0);

float2 mapUV(float2 uv) {
    if (rotation > 0.5 && rotation < 1.5) {
        uv = float2(uv.y, 1.0 - uv.x);
    } else if (rotation > 1.5 && rotation < 2.5) {
        uv = float2(1.0 - uv.x, 1.0 - uv.y);
    } else if (rotation > 2.5) {
        uv = float2(1.0 - uv.y, uv.x);
    }
    return uv * uvScale;
}

float4 yuvToRGBA(float y, float2 cbcr) {
    bool fullRange = (colorMode >= 1.5);
    bool bt601 = (colorMode > 0.5 && colorMode < 1.5) || (colorMode >= 2.5);
    float yf = fullRange ? y : (y * 255.0 - 16.0) / 219.0;
    // Both NV12 and AYUV use code 128 for neutral chroma.
    float2 c = (cbcr * 255.0 - 128.0) / (fullRange ? 255.0 : 224.0);
    float cb = c.x;
    float cr = c.y;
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

// A bounded contrast-adaptive luma pass. Leave chroma and exact 1:1 untouched.
float sharpLuma(float2 uv, float center, bool packed) {
    if (sharpen == 0) return center;
    float2 lo = texel * 0.5;
    float2 hi = max(lo, uvScale - lo);
    float2 x = float2(texel.x, 0), y = float2(0, texel.y);
    float2 u = clamp(uv-x, lo, hi), v = clamp(uv+x, lo, hi);
    float2 t = clamp(uv-y, lo, hi), b = clamp(uv+y, lo, hi);
    float4 n;
    if (packed) n = float4(texAYUV.Sample(samp,u).b, texAYUV.Sample(samp,v).b, texAYUV.Sample(samp,t).b, texAYUV.Sample(samp,b).b);
    else n = float4(texY.Sample(samp,u), texY.Sample(samp,v), texY.Sample(samp,t), texY.Sample(samp,b));
    float low = min(center,min(min(n.x,n.y),min(n.z,n.w)));
    float high = max(center,max(max(n.x,n.y),max(n.z,n.w)));
    float weight = -sharpen * sqrt(saturate(min(low,1-high) / max(high,0.001)));
    return clamp((center + weight * dot(n,float4(1,1,1,1))) / (1 + 4 * weight),low,high);
}

float4 PSMain(VSOut i) : SV_Target {
    float2 uv = mapUV(i.uv);
    float y = sharpLuma(uv, texY.Sample(samp, uv), false);
    float2 cbcr = texUV.Sample(samp, uv);
    return yuvToRGBA(y, cbcr);
}

// P010 stores limited-range 10-bit codes in the upper bits of each
// R16_UNORM component. Invert the BT.2020 non-constant luminance matrix
// in PQ space for a DXGI_COLOR_SPACE_RGB_FULL_G2084_NONE_P2020 buffer.
float4 PSMainP010(VSOut i) : SV_Target {
    float2 uv = mapUV(i.uv);
    const float codes = 65535.0 / 64.0;
    float y = (sharpLuma(uv, texY.Sample(samp, uv), false) * codes - 64.0) / 876.0;
    float2 c = (texUV.Sample(samp, uv) * codes - 512.0) / 896.0;
    float3 pq = y + float3(1.4746 * c.y,
                          -0.164553 * c.x - 0.571353 * c.y,
                           1.8814 * c.x);
    return float4(saturate(pq), 1.0);
}

float4 PSMainAYUV(VSOut i) : SV_Target {
    float2 uv = mapUV(i.uv);
    // DXGI_FORMAT_AYUV viewed as R8G8B8A8_UNORM stores (V, U, Y, A) in (r, g, b, a).
    float4 s = texAYUV.Sample(samp, uv);
    return yuvToRGBA(sharpLuma(uv, s.b, true), float2(s.g, s.r));
}
`

func (r *winRenderer) initVideoDevice() error {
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
	if err := wincom.CheckHR("D3D11CreateDevice", hr); err != nil {
		return err
	}

	if mt, err := r.dev.QueryInterface(&iidMultithread); err == nil {
		mt.Call(5, 1) // SetMultithreadProtected(TRUE)
		mt.Release()
	}

	var token uint32
	hr, _, _ = procMFCreateDXGIManager.Call(uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&r.dxgiMgr)))
	if wincom.CheckHR("MFCreateDXGIDeviceManager", hr) == nil && r.dxgiMgr != nil {
		_ = r.dxgiMgr.Invoke("ResetDevice", 7, r.dev, token)
	}

	return nil
}

func (r *winRenderer) initD3D11() error {
	if err := r.initVideoDevice(); err != nil {
		return err
	}
	dxgiDev, err := r.dev.QueryInterface(&iidIDXGIDevice)
	if err != nil {
		return err
	}
	defer dxgiDev.Release()

	adapter, err := dxgiDev.GetObject("GetAdapter", 7)
	if err != nil {
		return err
	}
	defer adapter.Release()

	factory, err := adapter.GetObject("GetParent(IDXGIFactory2)", 6, unsafe.Pointer(&iidIDXGIFactory2))
	if err != nil {
		return err
	}
	defer factory.Release()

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
		Flags:       pacingFlags(),
	}
	create := func() (*wincom.Object, error) {
		return factory.GetObject("CreateSwapChainForHwnd", 15, r.dev, r.hwnd, unsafe.Pointer(&desc), 0, 0)
	}
	r.swapChain, err = create()
	if err != nil && desc.Flags != 0 {
		desc.Flags = 0
		r.swapChain, err = create()
	}
	if err != nil {
		return err
	}
	r.pacer.init(r.swapChain, desc.Flags)
	r.queue.SetWindowsPacing(r.pacer.handle != 0)
	r.swapW, r.swapH = w, h

	if err := r.createRTV(); err != nil {
		return err
	}
	return r.initShaders()
}

func (r *winRenderer) createRTV() error {
	if r.rtv != nil {
		r.rtv.Release()
		r.rtv = nil
	}
	bb, err := r.swapChain.GetObject("GetBuffer", 9, uint32(0), unsafe.Pointer(&iidID3D11Texture2))
	if err != nil {
		return err
	}
	defer bb.Release()
	r.rtv, err = r.dev.GetObject("CreateRenderTargetView", 9, bb, 0)
	return err
}

func compileHLSL(entry, target string) (*wincom.Object, error) {
	src := []byte(nv12HLSL)
	ep := append([]byte(entry), 0)
	tg := append([]byte(target), 0)
	var blob, errBlob *wincom.Object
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
		errBlob.Release()
	}
	if err := wincom.CheckHR("D3DCompile("+entry+")", hr); err != nil {
		return nil, err
	}
	return blob, nil
}

func (r *winRenderer) initShaders() error {
	vsBlob, err := compileHLSL("VSMain", "vs_5_0")
	if err != nil {
		return err
	}
	defer vsBlob.Release()
	vsPtr := vsBlob.Call(3)
	vsLen := vsBlob.Call(4)
	r.vs, err = r.dev.GetObject("CreateVertexShader", 12, vsPtr, vsLen, 0)
	if err != nil {
		return err
	}

	psBlob, err := compileHLSL("PSMain", "ps_5_0")
	if err != nil {
		return err
	}
	defer psBlob.Release()
	psPtr := psBlob.Call(3)
	psLen := psBlob.Call(4)
	r.ps, err = r.dev.GetObject("CreatePixelShader", 15, psPtr, psLen, 0)
	if err != nil {
		return err
	}
	if ps444Blob, err444 := compileHLSL("PSMainAYUV", "ps_5_0"); err444 == nil {
		r.psAYUV, _ = r.dev.GetObject("CreatePixelShader(AYUV)", 15, ps444Blob.Call(3), ps444Blob.Call(4), 0)
		ps444Blob.Release()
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
	r.sampler, err = r.dev.GetObject("CreateSamplerState", 23, unsafe.Pointer(&sampDesc))
	if err != nil {
		return err
	}

	sampDesc.Filter = 0 // MIN_MAG_MIP_POINT
	r.pointSampler, err = r.dev.GetObject("CreateSamplerState(point)", 23, unsafe.Pointer(&sampDesc))
	if err != nil {
		return err
	}

	cbDesc := d3d11BufferDesc{
		ByteWidth: uint32(unsafe.Sizeof(shaderParams{})),
		Usage:     0,
		BindFlags: 4, // D3D11_BIND_CONSTANT_BUFFER
	}
	r.cbuf, err = r.dev.GetObject("CreateBuffer", 3, unsafe.Pointer(&cbDesc), 0)
	return err
}

func (r *winRenderer) applyPendingResize() bool {
	changed := r.outputChanged()
	r.resizeMu.Lock()
	if !r.resized {
		r.resizeMu.Unlock()
		return changed
	}
	w, h := r.wantW, r.wantH
	r.resized = false
	r.resizeMu.Unlock()

	if w == 0 || h == 0 || (w == r.swapW && h == r.swapH) || r.swapChain == nil {
		return changed
	}
	return r.resizeBackBuffer(w, h, r.swapPQ && r.mftHDR10 && r.mft != nil) || changed
}

// Keep the existing HWND swap chain across SDR/HDR changes. A failed PQ
// negotiation must still allow the next SDR sample to restore BGRA8.
func (r *winRenderer) resizeBackBuffer(w, h uint32, hdr bool) bool {
	if hdr && !r.checkHDRMonitor() {
		log.Print("[viewer/win] HDR10 inactive on the viewer's display")
		r.mftOutputFailed = true
		return false
	}
	if r.rtv != nil {
		r.rtv.Release()
		r.rtv = nil
	}
	// Unbind RTVs before ResizeBuffers.
	var nullRTV uintptr
	r.dc.Call(33, 1, unsafe.Pointer(&nullRTV), 0)
	format := uint32(87) // DXGI_FORMAT_B8G8R8A8_UNORM
	if hdr {
		format = 24 // DXGI_FORMAT_R10G10B10A2_UNORM
	}
	hr := r.swapChain.Call(13, uint32(2), w, h, format, r.pacer.flags)
	if r.deviceLost(hr) {
		return false
	}
	err := wincom.CheckHR("ResizeBuffers", hr)
	if err == nil {
		r.swapW, r.swapH = w, h
		if hdr || r.swapPQ {
			// Until SDR is confirmed, force a color-space reset on retries.
			r.swapPQ = true
			err = r.setSwapColorSpace(hdr)
			if err == nil {
				r.swapPQ = hdr
			}
		}
		if !hdr {
			r.forgetOutput()
		}
		if err == nil {
			err = r.createRTV()
		}
	}
	if err != nil {
		log.Printf("[viewer/win] configure back buffer (HDR10=%t): %v", hdr, err)
		if !r.checkDeviceRemoved() && hdr {
			r.mftOutputFailed = true
		}
		return false
	}
	return true
}

func (r *winRenderer) ensurePlanarTexture(w, h uint32, hdr bool) error {
	if r.nv12Tex != nil && r.nv12W == w && r.nv12H == h && r.planarP010 == hdr {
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
	yDesc := d3d11SRVDesc{Format: 61, ViewDimension: 4, MipLevels: 1}  // R8_UNORM
	uvDesc := d3d11SRVDesc{Format: 49, ViewDimension: 4, MipLevels: 1} // R8G8_UNORM
	if hdr {
		if err := r.initP010Shader(); err != nil {
			log.Printf("[viewer/win] HDR10 unavailable: %v", err)
			return err
		}
		desc.Format = winvideo.FormatP010
		yDesc.Format, uvDesc.Format = 56, 35 // R16_UNORM, R16G16_UNORM
	}
	var err error
	r.nv12Tex, err = r.dev.GetObject("CreateTexture2D(planar)", 5, unsafe.Pointer(&desc), 0)
	if err != nil {
		return err
	}
	r.srvY, err = r.dev.GetObject("CreateSRV(Y)", 7, r.nv12Tex, unsafe.Pointer(&yDesc))
	if err != nil {
		r.releaseNV12()
		return err
	}
	r.srvUV, err = r.dev.GetObject("CreateSRV(UV)", 7, r.nv12Tex, unsafe.Pointer(&uvDesc))
	if err != nil {
		r.releaseNV12()
		return err
	}
	r.nv12W, r.nv12H, r.planarP010 = w, h, hdr
	if r.visW == 0 || r.visW > w {
		r.visW = w
	}
	if r.visH == 0 || r.visH > h {
		r.visH = h
	}
	return nil
}

func (r *winRenderer) deviceLost(hr uintptr) bool {
	switch uint32(hr) {
	case 0x887a0005, 0x887a0007: // DXGI_ERROR_DEVICE_REMOVED, DXGI_ERROR_DEVICE_RESET
		r.gpuLost = true
	}
	if int32(hr) < 0 {
		return r.checkDeviceRemoved()
	}
	return r.gpuLost
}

func (r *winRenderer) checkDeviceRemoved() bool {
	if !r.gpuLost && r.dev != nil {
		r.gpuLost = int32(r.dev.Call(39)) < 0 // ID3D11Device::GetDeviceRemovedReason
	}
	return r.gpuLost
}

func (r *winRenderer) clearBlack() {
	if r.rtv == nil || r.swapChain == nil {
		return
	}
	if r.pacer.handle != 0 {
		return
	} // reserve the initial credit for the first decoded frame
	bg := [4]float32{0.027, 0.035, 0.055, 1.0}
	r.dc.Call(50, r.rtv, unsafe.Pointer(&bg[0]))
	r.deviceLost(r.swapChain.Call(8, 0, 0))
}

func (r *winRenderer) ensureAYUVTexture(w, h uint32) error {
	if r.ayuvTex != nil && r.ayuvW == w && r.ayuvH == h {
		return nil
	}
	r.releaseAYUV()
	desc := d3d11Texture2DDesc{
		Width:       w,
		Height:      h,
		MipLevels:   1,
		ArraySize:   1,
		Format:      100, // DXGI_FORMAT_AYUV
		SampleCount: 1,
		Usage:       0, // DEFAULT
		BindFlags:   8, // SHADER_RESOURCE
	}
	var err error
	r.ayuvTex, err = r.dev.GetObject("CreateTexture2D(AYUV)", 5, unsafe.Pointer(&desc), 0)
	if err != nil {
		return err
	}
	srvDesc := d3d11SRVDesc{Format: 28, ViewDimension: 4, MipLevels: 1} // DXGI_FORMAT_R8G8B8A8_UNORM
	r.srvAYUV, err = r.dev.GetObject("CreateSRV(AYUV)", 7, r.ayuvTex, unsafe.Pointer(&srvDesc))
	if err != nil {
		r.releaseAYUV()
		return err
	}
	r.ayuvW, r.ayuvH = w, h
	if r.visW == 0 || r.visW > w {
		r.visW = w
	}
	if r.visH == 0 || r.visH > h {
		r.visH = h
	}
	return nil
}

func (r *winRenderer) drawNV12() bool {
	if !r.drawCurrentVideo() {
		r.pacer.credit = r.pacer.paced()
		return false
	}
	interval := 0
	if r.pacer.paced() {
		interval = 1
	}
	hr := r.swapChain.Call(8, interval, 0)
	if !r.deviceLost(hr) && int32(hr) < 0 && r.swapPQ {
		r.mftOutputFailed = true
	}
	return int32(hr) >= 0 && hr != 0x087a0001 // DXGI_STATUS_OCCLUDED
}

func (r *winRenderer) drawCurrentVideo() bool {
	useAYUV := r.useAYUV && r.srvAYUV != nil && r.psAYUV != nil
	hdr := !useAYUV && !r.useSW && r.planarP010
	// A resize can race a decoder reset while the last texture is retained.
	// Never re-enter HDR using a frame from the retired decoder.
	if hdr && (!r.mftHDR10 || r.mft == nil) {
		return false
	}
	srvY, srvUV := r.srvY, r.srvUV
	texW, texH := r.nv12W, r.nv12H
	if useAYUV {
		texW, texH = r.ayuvW, r.ayuvH
	} else if r.useSW {
		srvY, srvUV = r.swSrvY, r.swSrvUV
		texW, texH = r.swW, r.swH
	}
	if texW == 0 || texH == 0 || r.swapW == 0 || r.swapH == 0 || (!useAYUV && (srvY == nil || srvUV == nil)) {
		return false
	}
	if hdr != r.swapPQ || r.rtv == nil || (hdr && r.outputFactory == nil) {
		if !r.resizeBackBuffer(r.swapW, r.swapH, hdr) {
			return false
		}
	}
	r.drawVideoTexture(srvY, srvUV, texW, texH, useAYUV, hdr)
	return true
}

func (r *winRenderer) drawVideoTexture(srvY, srvUV *wincom.Object, texW, texH uint32, useAYUV, hdr bool) {
	bg := [4]float32{0.027, 0.035, 0.055, 1.0}
	r.dc.Call(50, r.rtv, unsafe.Pointer(&bg[0]))

	rtvs := [1]*wincom.Object{r.rtv}
	r.dc.Call(33, 1, unsafe.Pointer(&rtvs[0]), 0)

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
	x, y, w, h, exact := viewport.Fit(int(r.swapW), int(r.swapH), int(dispW), int(dispH))
	vp := d3d11Viewport{TopLeftX: float32(x), TopLeftY: float32(y), Width: float32(w), Height: float32(h), MaxDepth: 1}

	r.dc.Call(44, 1, unsafe.Pointer(&vp))

	params := shaderParams{
		UVScaleX:  float32(visW / float64(texW)),
		UVScaleY:  float32(visH / float64(texH)),
		Rotation:  float32(rot / 90),
		ColorMode: r.colorMode,
		TexelX:    1 / float32(texW), TexelY: 1 / float32(texH),
	}
	if !exact {
		params.Sharpen = 0.10
	}
	r.dc.Call(48, r.cbuf, 0, 0, unsafe.Pointer(&params), 0, 0)

	sampler := r.sampler
	if exact {
		sampler = r.pointSampler
	}
	samps := [1]*wincom.Object{sampler}
	cbs := [1]*wincom.Object{r.cbuf}
	r.dc.Call(17, 0)                               // IASetInputLayout(nil)
	r.dc.Call(24, 4)                               // PRIMITIVE_TOPOLOGY_TRIANGLELIST
	r.dc.Call(11, r.vs, 0, 0)                      // VSSetShader
	r.dc.Call(16, 0, 1, unsafe.Pointer(&cbs[0]))   // PSSetConstantBuffers
	r.dc.Call(10, 0, 1, unsafe.Pointer(&samps[0])) // PSSetSamplers
	if useAYUV {
		srvs := [3]*wincom.Object{nil, nil, r.srvAYUV}
		r.dc.Call(9, r.psAYUV, 0, 0)
		r.dc.Call(8, 0, 3, unsafe.Pointer(&srvs[0]))
		r.dc.Call(13, 3, 0)
		var nullSRVs [3]uintptr
		r.dc.Call(8, 0, 3, unsafe.Pointer(&nullSRVs[0]))
	} else {
		srvs := [2]*wincom.Object{srvY, srvUV}
		ps := r.ps
		if hdr {
			ps = r.psP010
		}
		r.dc.Call(9, ps, 0, 0)
		r.dc.Call(8, 0, 2, unsafe.Pointer(&srvs[0]))
		r.dc.Call(13, 3, 0)
		var nullSRVs [2]uintptr
		r.dc.Call(8, 0, 2, unsafe.Pointer(&nullSRVs[0]))
	}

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
	r.swTexY, err = r.dev.GetObject("CreateTexture2D(SW_Y)", 5, unsafe.Pointer(&yDesc), 0)
	if err != nil {
		return err
	}
	r.swTexUV, err = r.dev.GetObject("CreateTexture2D(SW_UV)", 5, unsafe.Pointer(&uvDesc), 0)
	if err != nil {
		r.releaseSW()
		return err
	}
	ySRV := d3d11SRVDesc{Format: 61, ViewDimension: 4, MipLevels: 1}
	uvSRV := d3d11SRVDesc{Format: 49, ViewDimension: 4, MipLevels: 1}
	r.swSrvY, err = r.dev.GetObject("CreateSRV(SW_Y)", 7, r.swTexY, unsafe.Pointer(&ySRV))
	if err != nil {
		r.releaseSW()
		return err
	}
	r.swSrvUV, err = r.dev.GetObject("CreateSRV(SW_UV)", 7, r.swTexUV, unsafe.Pointer(&uvSRV))
	if err != nil {
		r.releaseSW()
		return err
	}
	r.swW, r.swH = w, h
	return nil
}

func (r *winRenderer) releaseSW() {
	if r.swSrvY != nil {
		r.swSrvY.Release()
		r.swSrvY = nil
	}
	if r.swSrvUV != nil {
		r.swSrvUV.Release()
		r.swSrvUV = nil
	}
	if r.swTexY != nil {
		r.swTexY.Release()
		r.swTexY = nil
	}
	if r.swTexUV != nil {
		r.swTexUV.Release()
		r.swTexUV = nil
	}
}

func (r *winRenderer) releaseNV12() {
	if r.srvY != nil {
		r.srvY.Release()
		r.srvY = nil
	}
	if r.srvUV != nil {
		r.srvUV.Release()
		r.srvUV = nil
	}
	if r.nv12Tex != nil {
		r.nv12Tex.Release()
		r.nv12Tex = nil
	}
}

func (r *winRenderer) releaseAYUV() {
	if r.srvAYUV != nil {
		r.srvAYUV.Release()
		r.srvAYUV = nil
	}
	if r.ayuvTex != nil {
		r.ayuvTex.Release()
		r.ayuvTex = nil
	}
}

func (r *winRenderer) releaseAll() {
	r.releaseMFT()
	r.forgetOutput()
	r.psP010.Release()
	r.psP010 = nil
	r.releaseNV12()
	r.releaseAYUV()
	r.releaseSW()
	if r.cbuf != nil {
		r.cbuf.Release()
		r.cbuf = nil
	}
	if r.pointSampler != nil {
		r.pointSampler.Release()
		r.pointSampler = nil
	}
	if r.sampler != nil {
		r.sampler.Release()
		r.sampler = nil
	}
	if r.psAYUV != nil {
		r.psAYUV.Release()
		r.psAYUV = nil
	}
	if r.ps != nil {
		r.ps.Release()
		r.ps = nil
	}
	if r.vs != nil {
		r.vs.Release()
		r.vs = nil
	}
	if r.rtv != nil {
		r.rtv.Release()
		r.rtv = nil
	}
	r.pacer.close()
	if r.swapChain != nil {
		r.swapChain.Release()
		r.swapChain = nil
	}
	if r.dxgiMgr != nil {
		r.dxgiMgr.Release()
		r.dxgiMgr = nil
	}
	if r.dc != nil {
		// Flush deferred destruction before replacing a flip-model swap chain.
		r.dc.Call(110) // ID3D11DeviceContext::ClearState
		r.dc.Call(111) // ID3D11DeviceContext::Flush
		r.dc.Release()
		r.dc = nil
	}
	if r.dev != nil {
		r.dev.Release()
		r.dev = nil
	}
}
