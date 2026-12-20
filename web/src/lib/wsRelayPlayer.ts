import { fetchWSTicket, getStoredToken } from "./api";
import { getWsBaseUrl } from "./platform";

export interface WSRelayStats {
  fps: number;
  videoKbps: number;
  audioKbps: number;
  codec: string;
  rttMs: number | null;
}

export interface WSRelayPlayerOptions {
  sessionId: string;
  canvas: HTMLCanvasElement | null;
  audioEnabled: boolean;
  onOpen?: () => void;
  onFirstFrame?: () => void;
  onPacket?: (bytes: number, video: boolean) => void;
  onFrame?: () => void;
  onControlMessage?: (rawText: string) => void;
  onStats?: (stats: WSRelayStats) => void;
  onAudioBlocked?: (message: string) => void;
  onError?: (message: string) => void;
  onClose?: () => void;
}

// Each HTMLCanvasElement can only call transferControlToOffscreen() once.
const transferredCanvases = new WeakSet<HTMLCanvasElement>();

const AUDIO_WORKLET_CODE = `
class XDeskPcmProcessor extends AudioWorkletProcessor {
  constructor() {
    super();
    this.cap = 16384; // ~340ms stereo ring buffer @ 48kHz
    this.mask = this.cap - 1;
    this.left = new Float32Array(this.cap);
    this.right = new Float32Array(this.cap);
    this.readIdx = 0;
    this.writeIdx = 0;
    this.primed = false;
    this.port.onmessage = (e) => {
      const { l, r } = e.data;
      if (!l || l.length === 0) return;
      const n = l.length;
      const rr = r || l;
      const queued = (this.writeIdx - this.readIdx) & this.mask;
      if (queued + n > 6144) {
        this.readIdx = (this.writeIdx - 1920) & this.mask;
      }
      for (let i = 0; i < n; i++) {
        this.left[this.writeIdx] = l[i];
        this.right[this.writeIdx] = rr[i];
        this.writeIdx = (this.writeIdx + 1) & this.mask;
      }
    };
  }
  process(_inputs, outputs) {
    const out = outputs[0];
    if (!out || out.length === 0) return true;
    const outL = out[0];
    const outR = out.length > 1 ? out[1] : null;
    const avail = (this.writeIdx - this.readIdx) & this.mask;
    if (!this.primed) {
      if (avail < 960) {
        outL.fill(0);
        if (outR) outR.fill(0);
        return true;
      }
      this.primed = true;
    }
    if (avail < outL.length) {
      this.primed = false;
      for (let i = 0; i < outL.length; i++) {
        if (this.readIdx !== this.writeIdx) {
          outL[i] = this.left[this.readIdx];
          if (outR) outR[i] = this.right[this.readIdx];
          this.readIdx = (this.readIdx + 1) & this.mask;
        } else {
          outL[i] = 0;
          if (outR) outR[i] = 0;
        }
      }
      return true;
    }
    for (let i = 0; i < outL.length; i++) {
      outL[i] = this.left[this.readIdx];
      if (outR) outR[i] = this.right[this.readIdx];
      this.readIdx = (this.readIdx + 1) & this.mask;
    }
    return true;
  }
}
registerProcessor("xdesk-pcm-processor", XDeskPcmProcessor);
`;

const VIDEO_WORKER_CODE = `
function extractAvcCodec(data) {
  const len = data.length;
  for (let i = 0; i + 4 < len; i++) {
    let scLen = 0;
    if (data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 1) scLen = 3;
    else if (i + 5 < len && data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 0 && data[i + 3] === 1) scLen = 4;
    if (scLen > 0) {
      const start = i + scLen;
      if (start + 3 < len && (data[start] & 0x1f) === 7) {
        const p = data[start + 1].toString(16).padStart(2, "0");
        const c = data[start + 2].toString(16).padStart(2, "0");
        const l = data[start + 3].toString(16).padStart(2, "0");
        return "avc1." + p + c + l;
      }
    }
  }
  return "avc1.42e01f";
}
function stripEPB(bytes, start, maxLen) {
  const out = [];
  let zeros = 0;
  for (let i = start; i < bytes.length && out.length < maxLen; i++) {
    const b = bytes[i];
    if (zeros >= 2 && b === 3) { zeros = 0; continue; }
    out.push(b);
    zeros = b === 0 ? zeros + 1 : 0;
  }
  return out;
}
function rev32(v) {
  let x = v >>> 0, r = 0;
  for (let i = 0; i < 32; i++) { r = (r << 1) | (x & 1); x >>>= 1; }
  return r >>> 0;
}
function extractHevcCodec(data) {
  const len = data.length;
  for (let i = 0; i + 4 < len; i++) {
    let scLen = 0;
    if (data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 1) scLen = 3;
    else if (i + 5 < len && data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 0 && data[i + 3] === 1) scLen = 4;
    if (scLen > 0) {
      const start = i + scLen;
      if (start + 2 < len && ((data[start] >> 1) & 0x3f) === 33) {
        const rbsp = stripEPB(data, start + 3, 12);
        if (rbsp.length >= 12) {
          const ps = (rbsp[0] >> 6) & 0x03;
          const tf = (rbsp[0] >> 5) & 0x01;
          const pi = rbsp[0] & 0x1f;
          const compat = ((rbsp[1] << 24) | (rbsp[2] << 16) | (rbsp[3] << 8) | rbsp[4]) >>> 0;
          const space = ["", "A", "B", "C"][ps] || "";
          return "hvc1." + space + pi + "." + rev32(compat).toString(16) + "." + (tf ? "H" : "L") + rbsp[11] + ".B0";
        }
      }
    }
  }
  return "hvc1.1.6.L120.B0";
}

let canvas = null;
let gl = null;
let glTex = null;
let glProg = null;
let glVao = null;
let ctx2d = null;
let decoder = null;
let configuredCodec = "";
let gotKeyframe = false;
let lastKeyReq = 0;
let pendingFrame = null;
let rafPending = false;
let closed = false;

function initCanvas(c) {
  canvas = c;
  try {
    const g = c.getContext("webgl2", {
      alpha: false, antialias: false, depth: false, stencil: false,
      desynchronized: true, powerPreference: "high-performance", preserveDrawingBuffer: true
    });
    if (g) {
      const vsSrc = "#version 300 es\\nconst vec2 pos[4]=vec2[](vec2(-1.,-1.),vec2(1.,-1.),vec2(-1.,1.),vec2(1.,1.));const vec2 uv[4]=vec2[](vec2(0.,1.),vec2(1.,1.),vec2(0.,0.),vec2(1.,0.));out vec2 vUv;void main(){vUv=uv[gl_VertexID];gl_Position=vec4(pos[gl_VertexID],0.,1.);}";
      const fsSrc = "#version 300 es\\nprecision mediump float;uniform sampler2D uTex;in vec2 vUv;out vec4 fragColor;void main(){fragColor=texture(uTex,vUv);}";
      const vs = g.createShader(g.VERTEX_SHADER); g.shaderSource(vs, vsSrc); g.compileShader(vs);
      const fs = g.createShader(g.FRAGMENT_SHADER); g.shaderSource(fs, fsSrc); g.compileShader(fs);
      const prog = g.createProgram(); g.attachShader(prog, vs); g.attachShader(prog, fs); g.linkProgram(prog);
      g.deleteShader(vs); g.deleteShader(fs);
      if (g.getProgramParameter(prog, g.LINK_STATUS)) {
        gl = g; glProg = prog; glVao = g.createVertexArray(); glTex = g.createTexture();
        g.bindTexture(g.TEXTURE_2D, glTex);
        g.texParameteri(g.TEXTURE_2D, g.TEXTURE_WRAP_S, g.CLAMP_TO_EDGE);
        g.texParameteri(g.TEXTURE_2D, g.TEXTURE_WRAP_T, g.CLAMP_TO_EDGE);
        g.texParameteri(g.TEXTURE_2D, g.TEXTURE_MIN_FILTER, g.LINEAR);
        g.texParameteri(g.TEXTURE_2D, g.TEXTURE_MAG_FILTER, g.LINEAR);
        return;
      }
    }
  } catch {}
  ctx2d = c.getContext("2d", { alpha: false, desynchronized: true });
}

function paintFrame() {
  rafPending = false;
  const f = pendingFrame;
  pendingFrame = null;
  if (!f) return;
  try {
    if (canvas) {
      const w = f.displayWidth || f.codedWidth;
      const h = f.displayHeight || f.codedHeight;
      if (w > 0 && h > 0 && (canvas.width !== w || canvas.height !== h)) {
        canvas.width = w;
        canvas.height = h;
      }
      if (gl && glProg && glTex) {
        gl.viewport(0, 0, canvas.width, canvas.height);
        gl.useProgram(glProg);
        gl.bindVertexArray(glVao);
        gl.activeTexture(gl.TEXTURE0);
        gl.bindTexture(gl.TEXTURE_2D, glTex);
        gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, f);
        gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
      } else if (ctx2d) {
        ctx2d.drawImage(f, 0, 0, canvas.width, canvas.height);
      }
      self.postMessage({ type: "presented", width: w, height: h });
    }
  } finally {
    f.close();
  }
}

function ensureDecoder(codec) {
  if (typeof VideoDecoder === "undefined" || typeof EncodedVideoChunk === "undefined") {
    self.postMessage({ type: "unsupported" });
    return null;
  }
  if (decoder && decoder.state === "configured" && configuredCodec === codec) return decoder;
  if (decoder) { try { if (decoder.state !== "closed") decoder.close(); } catch {} }
  const dec = new VideoDecoder({
    output: (frame) => {
      if (closed) { frame.close(); return; }
      if (pendingFrame) pendingFrame.close();
      pendingFrame = frame;
      if (!rafPending) {
        rafPending = true;
        if (typeof requestAnimationFrame === "function") requestAnimationFrame(paintFrame);
        else setTimeout(paintFrame, 0);
      }
    },
    error: () => {
      gotKeyframe = false;
      if (configuredCodec.startsWith("hvc1.")) {
        self.postMessage({ type: "hevc.failed" });
      }
    }
  });
  dec.configure({ codec, optimizeForLatency: true, hardwareAcceleration: "prefer-hardware" });
  decoder = dec;
  configuredCodec = codec;
  return dec;
}

self.onmessage = (ev) => {
  const m = ev.data;
  if (m.type === "init") {
    initCanvas(m.canvas);
  } else if (m.type === "close") {
    closed = true;
    if (pendingFrame) { try { pendingFrame.close(); } catch {} pendingFrame = null; }
    if (decoder) { try { if (decoder.state !== "closed") decoder.close(); } catch {} decoder = null; }
  } else if (m.type === "frame") {
    if (closed) return;
    if (!gotKeyframe && !m.isKey) return;
    const data = m.data;
    const codec = m.isAV1
      ? "av01.0.08M.08"
      : m.isHEVC
        ? (m.isKey ? extractHevcCodec(data) : configuredCodec || "hvc1.1.6.L120.B0")
        : (m.isKey ? extractAvcCodec(data) : configuredCodec || "avc1.42e01f");
    const dec = ensureDecoder(codec);
    if (!dec) return;
    const now = performance.now();
    if (!m.isKey && dec.decodeQueueSize > 16) {
      gotKeyframe = false;
      if (now - lastKeyReq >= 500) { lastKeyReq = now; self.postMessage({ type: "keyframe.req" }); }
      return;
    }
    if (!m.isKey && dec.decodeQueueSize > 6 && now - lastKeyReq >= 800) {
      lastKeyReq = now;
      self.postMessage({ type: "keyframe.req" });
    }
    if (m.isKey) gotKeyframe = true;
    try {
      dec.decode(new EncodedVideoChunk({ type: m.isKey ? "key" : "delta", timestamp: m.tsMs * 1000, data }));
    } catch {
      gotKeyframe = false;
    }
  }
};
`;

class WebGL2FrameRenderer {
  private gl: WebGL2RenderingContext;
  private tex: WebGLTexture | null;
  private prog: WebGLProgram | null;
  private vao: WebGLVertexArrayObject | null;

  constructor(gl: WebGL2RenderingContext) {
    this.gl = gl;
    const vsSrc = `#version 300 es
      const vec2 pos[4] = vec2[](vec2(-1.0,-1.0), vec2(1.0,-1.0), vec2(-1.0,1.0), vec2(1.0,1.0));
      const vec2 uv[4]  = vec2[](vec2(0.0, 1.0),  vec2(1.0, 1.0), vec2(0.0, 0.0), vec2(1.0, 0.0));
      out vec2 vUv;
      void main() { vUv = uv[gl_VertexID]; gl_Position = vec4(pos[gl_VertexID], 0.0, 1.0); }
    `;
    const fsSrc = `#version 300 es
      precision mediump float;
      uniform sampler2D uTex;
      in vec2 vUv;
      out vec4 fragColor;
      void main() { fragColor = texture(uTex, vUv); }
    `;
    const vs = this.compile(gl.VERTEX_SHADER, vsSrc);
    const fs = this.compile(gl.FRAGMENT_SHADER, fsSrc);
    const prog = gl.createProgram();
    if (!vs || !fs || !prog) throw new Error("webgl2 init failed");
    gl.attachShader(prog, vs);
    gl.attachShader(prog, fs);
    gl.linkProgram(prog);
    gl.deleteShader(vs);
    gl.deleteShader(fs);
    if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) {
      gl.deleteProgram(prog);
      throw new Error("webgl2 link failed");
    }
    this.prog = prog;
    this.vao = gl.createVertexArray();
    this.tex = gl.createTexture();
    gl.bindTexture(gl.TEXTURE_2D, this.tex);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  }

  private compile(type: number, src: string): WebGLShader | null {
    const sh = this.gl.createShader(type);
    if (!sh) return null;
    this.gl.shaderSource(sh, src);
    this.gl.compileShader(sh);
    if (!this.gl.getShaderParameter(sh, this.gl.COMPILE_STATUS)) {
      this.gl.deleteShader(sh);
      return null;
    }
    return sh;
  }

  draw(frame: VideoFrame, w: number, h: number): void {
    const gl = this.gl;
    if (!this.prog || !this.tex) return;
    gl.viewport(0, 0, w, h);
    gl.useProgram(this.prog);
    gl.bindVertexArray(this.vao);
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, this.tex);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, frame);
    gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
  }

  dispose(): void {
    const gl = this.gl;
    if (this.tex) gl.deleteTexture(this.tex);
    if (this.vao) gl.deleteVertexArray(this.vao);
    if (this.prog) gl.deleteProgram(this.prog);
    this.tex = null;
    this.vao = null;
    this.prog = null;
  }
}

function extractAvcCodecFromAnnexB(data: Uint8Array): string {
  const len = data.length;
  for (let i = 0; i + 4 < len; i++) {
    let scLen = 0;
    if (data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 1) {
      scLen = 3;
    } else if (i + 5 < len && data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 0 && data[i + 3] === 1) {
      scLen = 4;
    }
    if (scLen > 0) {
      const start = i + scLen;
      if (start + 3 < len && (data[start] & 0x1f) === 7) {
        const p = data[start + 1].toString(16).padStart(2, "0");
        const c = data[start + 2].toString(16).padStart(2, "0");
        const l = data[start + 3].toString(16).padStart(2, "0");
        return `avc1.${p}${c}${l}`;
      }
    }
  }
  return "avc1.42e01f";
}

function stripEmulationPrevention(bytes: Uint8Array, start: number, maxLen: number): number[] {
  const out: number[] = [];
  let zeros = 0;
  for (let i = start; i < bytes.length && out.length < maxLen; i++) {
    const b = bytes[i];
    if (zeros >= 2 && b === 3) {
      zeros = 0;
      continue;
    }
    out.push(b);
    zeros = b === 0 ? zeros + 1 : 0;
  }
  return out;
}

function reverseBits32(v: number): number {
  let x = v >>> 0;
  let r = 0;
  for (let i = 0; i < 32; i++) {
    r = (r << 1) | (x & 1);
    x >>>= 1;
  }
  return r >>> 0;
}

function extractHevcCodecFromAnnexB(data: Uint8Array): string {
  const len = data.length;
  for (let i = 0; i + 4 < len; i++) {
    let scLen = 0;
    if (data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 1) {
      scLen = 3;
    } else if (i + 5 < len && data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 0 && data[i + 3] === 1) {
      scLen = 4;
    }
    if (scLen > 0) {
      const start = i + scLen;
      if (start + 2 < len) {
        const nalType = (data[start] >> 1) & 0x3f;
        if (nalType === 33) {
          const rbsp = stripEmulationPrevention(data, start + 3, 12);
          if (rbsp.length >= 12) {
            const profileSpace = (rbsp[0] >> 6) & 0x03;
            const tierFlag = (rbsp[0] >> 5) & 0x01;
            const profileIdc = rbsp[0] & 0x1f;
            const compat = ((rbsp[1] << 24) | (rbsp[2] << 16) | (rbsp[3] << 8) | rbsp[4]) >>> 0;
            const compatHex = reverseBits32(compat).toString(16);
            const levelIdc = rbsp[11];
            const spaceStr = ["", "A", "B", "C"][profileSpace] || "";
            const tierStr = tierFlag ? "H" : "L";
            return `hvc1.${spaceStr}${profileIdc}.${compatHex}.${tierStr}${levelIdc}.B0`;
          }
        }
      }
    }
  }
  return "hvc1.1.6.L120.B0";
}

export class WSRelayPlayer {
  private ws: WebSocket | null = null;
  private canvas: HTMLCanvasElement | null = null;
  private videoWorker: Worker | null = null;
  private videoWorkerUrl: string | null = null;
  private glRenderer: WebGL2FrameRenderer | null = null;
  private ctx2d: CanvasRenderingContext2D | null = null;
  private videoDecoder: VideoDecoder | null = null;
  private configuredCodec = "";
  private gotKeyframe = false;
  private lastKeyframeReqAt = 0;
  private firstFrameFired = false;
  private unsupportedNotified = false;
  private closed = false;
  private pendingFrame: VideoFrame | null = null;
  private rafId: number | null = null;

  private audioDecoder: AudioDecoder | null = null;
  private audioCtx: AudioContext | null = null;
  private gainNode: GainNode | null = null;
  private workletNode: AudioWorkletNode | null = null;
  private workletReady = false;
  private nextAudioTime = 0;
  private audioEnabled: boolean;

  private encoder = new TextEncoder();
  private textDecoder = new TextDecoder();
  private sendBuf = new Uint8Array(2048);

  private frameCount = 0;
  private byteCount = 0;
  private audioBytes = 0;
  private statsTimer: number | null = null;
  private pingTimer: number | null = null;
  private lastRttMs: number | null = null;
  private activeCodecLabel = "";

  constructor(private opts: WSRelayPlayerOptions) {
    this.audioEnabled = opts.audioEnabled;
    this.setCanvas(opts.canvas);
    this.connect();
  }

  private disposeVideoWorker(): void {
    if (this.videoWorker) {
      try {
        this.videoWorker.postMessage({ type: "close" });
        this.videoWorker.terminate();
      } catch {
        // ignore
      }
      this.videoWorker = null;
    }
    if (this.videoWorkerUrl) {
      URL.revokeObjectURL(this.videoWorkerUrl);
      this.videoWorkerUrl = null;
    }
  }

  setCanvas(canvas: HTMLCanvasElement | null): void {
    if (this.canvas === canvas && (this.videoWorker || this.glRenderer || this.ctx2d)) return;
    this.disposeVideoWorker();
    this.glRenderer?.dispose();
    this.glRenderer = null;
    this.ctx2d = null;
    this.canvas = canvas;
    if (!canvas) return;

    // Prefer off-main-thread Web Worker + OffscreenCanvas WebGL2 decoding/rendering
    // so UI events, React updates, and GC never cause video frame drops.
    if (
      typeof Worker !== "undefined" &&
      typeof VideoDecoder !== "undefined" &&
      typeof canvas.transferControlToOffscreen === "function" &&
      !transferredCanvases.has(canvas)
    ) {
      try {
        const offscreen = canvas.transferControlToOffscreen();
        transferredCanvases.add(canvas);
        const blob = new Blob([VIDEO_WORKER_CODE], { type: "application/javascript" });
        const url = URL.createObjectURL(blob);
        const worker = new Worker(url);
        worker.onmessage = (ev) => {
          if (this.closed) return;
          const m = ev.data as { type?: string };
          if (m.type === "presented") {
            this.frameCount++;
            this.opts.onFrame?.();
            if (!this.firstFrameFired) {
              this.firstFrameFired = true;
              this.opts.onFirstFrame?.();
            }
          } else if (m.type === "keyframe.req") {
            this.sendCtrl(JSON.stringify({ type: "keyframe.req" }));
          } else if (m.type === "hevc.failed") {
            this.sendCtrl(JSON.stringify({ type: "stream.prefs", ws_hevc: false }));
          } else if (m.type === "unsupported" && !this.unsupportedNotified) {
            this.unsupportedNotified = true;
            const msg = !window.isSecureContext
              ? "WS 中转需要通过 HTTPS（或 localhost）访问才能启用浏览器 WebCodecs 解码，请切换 HTTPS 地址或改用桌面端"
              : "当前浏览器不支持 WebCodecs 硬件解码，请使用最新版 Chrome / Edge / Safari 或桌面端";
            this.opts.onError?.(msg);
          }
        };
        worker.postMessage({ type: "init", canvas: offscreen }, [offscreen]);
        this.videoWorker = worker;
        this.videoWorkerUrl = url;
        return;
      } catch {
        // fall back to main-thread WebGL2 / 2D rendering
      }
    }

    if (transferredCanvases.has(canvas)) return;

    try {
      const gl = canvas.getContext("webgl2", {
        alpha: false,
        antialias: false,
        depth: false,
        stencil: false,
        desynchronized: true,
        powerPreference: "high-performance",
        preserveDrawingBuffer: true,
      });
      if (gl) {
        this.glRenderer = new WebGL2FrameRenderer(gl);
        return;
      }
    } catch {
      // fall back to 2D canvas
    }
    this.ctx2d = canvas.getContext("2d", { alpha: false, desynchronized: true });
  }

  setAudioEnabled(on: boolean): void {
    this.audioEnabled = on;
    if (!on) this.releaseAudio();
  }

  private initAudioWorklet(ctx: AudioContext, gain: GainNode): void {
    if (typeof AudioWorkletNode === "undefined" || !ctx.audioWorklet) return;
    const blob = new Blob([AUDIO_WORKLET_CODE], { type: "application/javascript" });
    const url = URL.createObjectURL(blob);
    void ctx.audioWorklet
      .addModule(url)
      .then(() => {
        URL.revokeObjectURL(url);
        if (this.closed || this.audioCtx !== ctx || !this.audioEnabled) return;
        const node = new AudioWorkletNode(ctx, "xdesk-pcm-processor", {
          numberOfInputs: 0,
          numberOfOutputs: 1,
          outputChannelCount: [2],
        });
        node.connect(gain);
        this.workletNode = node;
        this.workletReady = true;
      })
      .catch(() => {
        URL.revokeObjectURL(url);
        this.workletReady = false;
      });
  }

  unlockAudio(): boolean {
    if (this.closed) return false;
    this.audioEnabled = true;
    try {
      if (typeof AudioDecoder === "undefined" || typeof EncodedAudioChunk === "undefined") {
        this.audioFailed("当前浏览器不支持中继音频解码");
        return false;
      }
      if (!this.audioCtx) {
        const Ctx = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
        this.audioCtx = new Ctx({ sampleRate: 48000, latencyHint: "interactive" });
        this.gainNode = this.audioCtx.createGain();
        this.gainNode.connect(this.audioCtx.destination);
        this.nextAudioTime = this.audioCtx.currentTime + 0.02;
        this.initAudioWorklet(this.audioCtx, this.gainNode);
      }
      const ctx = this.audioCtx;
      if (ctx.state === "suspended") {
        const blocked = () => {
          if (ctx === this.audioCtx && ctx.state !== "running") this.audioFailed("点击开启声音");
        };
        void ctx.resume().catch(blocked);
        window.setTimeout(blocked, 800);
      }
      return true;
    } catch {
      this.audioFailed("无法打开音频输出");
      return false;
    }
  }

  private audioFailed(message: string): void {
    if (!this.audioEnabled || this.closed) return;
    this.setAudioEnabled(false);
    this.opts.onAudioBlocked?.(message);
  }

  private sendPacket(kind: number, jsonText: string): boolean {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) return false;
    const body = this.encoder.encode(jsonText);
    const total = 1 + body.length;
    if (total <= this.sendBuf.length) {
      this.sendBuf[0] = kind;
      this.sendBuf.set(body, 1);
      this.ws.send(this.sendBuf.subarray(0, total));
    } else {
      const pkt = new Uint8Array(total);
      pkt[0] = kind;
      pkt.set(body, 1);
      this.ws.send(pkt);
    }
    return true;
  }

  sendCtrl(jsonText: string): boolean {
    return this.sendPacket(0x03, jsonText);
  }

  sendInput(jsonText: string): void {
    void this.sendPacket(0x04, jsonText);
  }

  close(): void {
    this.closed = true;
    this.disposeVideoWorker();
    if (this.rafId !== null) {
      window.cancelAnimationFrame(this.rafId);
      this.rafId = null;
    }
    if (this.pendingFrame) {
      try {
        this.pendingFrame.close();
      } catch {
        // ignore
      }
      this.pendingFrame = null;
    }
    this.glRenderer?.dispose();
    this.glRenderer = null;
    this.ctx2d = null;
    if (this.statsTimer !== null) {
      window.clearInterval(this.statsTimer);
      this.statsTimer = null;
    }
    if (this.pingTimer !== null) {
      window.clearInterval(this.pingTimer);
      this.pingTimer = null;
    }
    if (this.ws) {
      this.ws.onopen = null;
      this.ws.onmessage = null;
      this.ws.onerror = null;
      this.ws.onclose = null;
      this.ws.close();
      this.ws = null;
    }
    if (this.videoDecoder) {
      try {
        if (this.videoDecoder.state !== "closed") {
          this.videoDecoder.close();
        }
      } catch {
        // ignore
      }
      this.videoDecoder = null;
    }
    this.releaseAudio();
  }

  private releaseAudio(): void {
    this.workletReady = false;
    if (this.workletNode) {
      try {
        this.workletNode.disconnect();
      } catch {
        // ignore
      }
      this.workletNode = null;
    }
    if (this.audioDecoder) {
      try {
        if (this.audioDecoder.state !== "closed") {
          this.audioDecoder.close();
        }
      } catch {
        // ignore
      }
      this.audioDecoder = null;
    }
    if (this.audioCtx) {
      void this.audioCtx.close().catch(() => {});
      this.audioCtx = null;
      this.gainNode = null;
    }
  }

  private connect(): void {
    void this.openSocket();
  }

  private async openSocket(): Promise<void> {
    let authParam = "";
    try {
      const { ticket } = await fetchWSTicket();
      if (ticket) authParam = `ticket=${encodeURIComponent(ticket)}`;
    } catch {
      // fall back to legacy token query for older servers
    }
    if (this.closed) return;
    if (!authParam) {
      authParam = `token=${encodeURIComponent(getStoredToken())}`;
    }
    const url = `${getWsBaseUrl()}/ws/relay?${authParam}&session_id=${encodeURIComponent(this.opts.sessionId)}&role=controller`;
    const ws = new WebSocket(url);
    ws.binaryType = "arraybuffer";
    this.ws = ws;

    ws.onopen = () => {
      if (this.closed) return;
      this.startStatsLoop();
      this.opts.onOpen?.();
    };

    ws.onmessage = (ev) => {
      if (this.closed || !(ev.data instanceof ArrayBuffer)) return;
      const bytes = new Uint8Array(ev.data);
      if (bytes.length < 2) return;
      const kind = bytes[0];
      if (kind === 0x01) {
        if (bytes.length > 6) {
          this.byteCount += bytes.length - 6;
          this.opts.onPacket?.(bytes.length - 6, true);
        }
        this.handleVideoFrame(bytes);
      } else if (kind === 0x02) {
        this.audioBytes += bytes.length - 1;
        this.opts.onPacket?.(bytes.length - 1, false);
        try { this.handleAudioFrame(bytes.subarray(1)); } catch { this.audioFailed("音频解码不可用"); }
      } else if (kind === 0x03) {
        const text = this.textDecoder.decode(bytes.subarray(1));
        try {
          const parsed = JSON.parse(text) as { type?: string; ts?: number };
          if (parsed.type === "relay.pong" && typeof parsed.ts === "number") {
            const rtt = Math.round(performance.now() - parsed.ts);
            if (rtt >= 0 && rtt < 60000) {
              this.lastRttMs = Math.max(1, rtt);
            }
            return;
          }
        } catch {
          // forward non-JSON or unrecognized control payloads
        }
        this.opts.onControlMessage?.(text);
      }
    };

    ws.onerror = () => {
      if (!this.closed) {
        this.opts.onError?.("单端口中继连接异常，请确认服务端可访问");
      }
    };

    ws.onclose = () => {
      if (!this.closed) {
        this.close();
        this.opts.onClose?.();
      }
    };
  }

  private startStatsLoop(): void {
    if (this.statsTimer !== null) {
      window.clearInterval(this.statsTimer);
    }
    if (this.pingTimer !== null) {
      window.clearInterval(this.pingTimer);
    }
    let lastTs = performance.now();
    this.statsTimer = window.setInterval(() => {
      const now = performance.now();
      const dt = Math.max(0.1, (now - lastTs) / 1000);
      lastTs = now;
      const fps = Math.round(this.frameCount / dt);
      const videoKbps = (this.byteCount * 8) / dt / 1000;
      const audioKbps = (this.audioBytes * 8) / dt / 1000;
      this.audioBytes = 0;
      this.frameCount = 0;
      this.byteCount = 0;
      this.opts.onStats?.({
        fps,
        videoKbps,
        audioKbps,
        codec: this.activeCodecLabel,
        rttMs: this.lastRttMs,
      });
    }, 1000);
    this.sendCtrl(JSON.stringify({ type: "relay.ping", ts: performance.now() }));
    this.pingTimer = window.setInterval(() => {
      this.sendCtrl(JSON.stringify({ type: "relay.ping", ts: performance.now() }));
    }, 2000);
  }

  private ensureVideoDecoder(codec: string): VideoDecoder | null {
    if (typeof VideoDecoder === "undefined" || typeof EncodedVideoChunk === "undefined") {
      if (!this.unsupportedNotified) {
        this.unsupportedNotified = true;
        const msg = !window.isSecureContext
          ? "WS 中转需要通过 HTTPS（或 localhost）访问才能启用浏览器 WebCodecs 解码，请切换 HTTPS 地址或改用桌面端"
          : "当前浏览器不支持 WebCodecs 硬件解码，请使用最新版 Chrome / Edge / Safari 或桌面端";
        this.opts.onError?.(msg);
      }
      return null;
    }

    if (this.videoDecoder && this.videoDecoder.state === "configured" && this.configuredCodec === codec) {
      return this.videoDecoder;
    }

    if (this.videoDecoder) {
      try {
        if (this.videoDecoder.state !== "closed") {
          this.videoDecoder.close();
        }
      } catch {
        // ignore
      }
    }

    const dec = new VideoDecoder({
      output: (frame) => {
        if (this.closed) {
          frame.close();
          return;
        }
        if (this.pendingFrame) {
          this.pendingFrame.close();
        }
        this.pendingFrame = frame;
        this.frameCount++;
        this.opts.onFrame?.();
        if (!this.firstFrameFired) {
          this.firstFrameFired = true;
          this.opts.onFirstFrame?.();
        }
        if (this.rafId === null) {
          this.rafId = window.requestAnimationFrame(() => {
            this.rafId = null;
            const latest = this.pendingFrame;
            this.pendingFrame = null;
            if (!latest) return;
            try {
              if (this.canvas) {
                const w = latest.displayWidth || latest.codedWidth;
                const h = latest.displayHeight || latest.codedHeight;
                if (w > 0 && h > 0 && (this.canvas.width !== w || this.canvas.height !== h)) {
                  this.canvas.width = w;
                  this.canvas.height = h;
                }
                if (this.glRenderer) {
                  this.glRenderer.draw(latest, this.canvas.width, this.canvas.height);
                } else if (this.ctx2d) {
                  this.ctx2d.drawImage(latest, 0, 0, this.canvas.width, this.canvas.height);
                }
              }
            } finally {
              latest.close();
            }
          });
        }
      },
      error: () => {
        this.gotKeyframe = false;
      },
    });

    dec.configure({
      codec,
      optimizeForLatency: true,
      hardwareAcceleration: "prefer-hardware",
    });
    this.videoDecoder = dec;
    this.configuredCodec = codec;
    return dec;
  }

  private handleVideoFrame(bytes: Uint8Array): void {
    if (bytes.length <= 6) return;
    const isKey = (bytes[1] & 1) !== 0;
    const isHEVC = (bytes[1] & 2) !== 0;
    const isAV1 = (bytes[1] & 4) !== 0;
    const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    const tsMs = view.getUint32(2, false);
    const nalBytes = bytes.subarray(6);

    this.activeCodecLabel = isAV1 ? "AV1" : isHEVC ? "H.265" : "H.264";

    if (this.videoWorker) {
      // Transfer a tight slice copy zero-copy into the dedicated decode/render Worker.
      const copy = new Uint8Array(nalBytes.byteLength);
      copy.set(nalBytes);
      this.videoWorker.postMessage(
        { type: "frame", isKey, isHEVC, isAV1, tsMs, data: copy },
        [copy.buffer],
      );
      return;
    }

    if (!this.gotKeyframe && !isKey) {
      return;
    }

    const codec = isAV1
      ? "av01.0.08M.08"
      : isHEVC
        ? isKey
          ? extractHevcCodecFromAnnexB(nalBytes)
          : this.configuredCodec || "hvc1.1.6.L120.B0"
        : isKey
          ? extractAvcCodecFromAnnexB(nalBytes)
          : this.configuredCodec || "avc1.42e01f";
    const dec = this.ensureVideoDecoder(codec);
    if (!dec) return;

    if (!isKey && dec.decodeQueueSize > 16) {
      this.gotKeyframe = false;
      const now = performance.now();
      if (now - this.lastKeyframeReqAt >= 500) {
        this.lastKeyframeReqAt = now;
        this.sendCtrl(JSON.stringify({ type: "keyframe.req" }));
      }
      return;
    }
    if (!isKey && dec.decodeQueueSize > 6) {
      const now = performance.now();
      if (now - this.lastKeyframeReqAt >= 800) {
        this.lastKeyframeReqAt = now;
        this.sendCtrl(JSON.stringify({ type: "keyframe.req" }));
      }
    }

    if (isKey) {
      this.gotKeyframe = true;
    }

    try {
      dec.decode(
        new EncodedVideoChunk({
          type: isKey ? "key" : "delta",
          timestamp: tsMs * 1000,
          data: nalBytes,
        }),
      );
    } catch {
      this.gotKeyframe = false;
    }
  }

  private handleAudioFrame(opusBytes: Uint8Array): void {
    if (!this.audioEnabled || opusBytes.length === 0) return;
    if (!this.audioCtx && !this.unlockAudio()) return;
    if (this.audioCtx?.state !== "running") return;

    if (!this.audioDecoder || this.audioDecoder.state === "closed") {
      const decoder = new AudioDecoder({
        output: (data) => {
          try {
            if (decoder !== this.audioDecoder || !this.audioCtx || !this.gainNode) return;
            const frames = data.numberOfFrames;
            const channels = Math.min(2, data.numberOfChannels || 2);
            if (this.workletReady && this.workletNode) {
              const l = new Float32Array(frames);
              data.copyTo(l, { planeIndex: 0, format: "f32-planar" });
              if (channels > 1) {
                const r = new Float32Array(frames);
                data.copyTo(r, { planeIndex: 1, format: "f32-planar" });
                this.workletNode.port.postMessage({ l, r }, [l.buffer, r.buffer]);
              } else {
                this.workletNode.port.postMessage({ l }, [l.buffer]);
              }
              return;
            }
            const buf = this.audioCtx.createBuffer(channels, frames, data.sampleRate || 48000);
            for (let ch = 0; ch < channels; ch++) {
              data.copyTo(buf.getChannelData(ch), { planeIndex: ch, format: "f32-planar" });
            }
            const src = this.audioCtx.createBufferSource();
            src.buffer = buf;
            src.connect(this.gainNode);
            const now = this.audioCtx.currentTime;
            if (this.nextAudioTime - now > 0.15) {
              this.nextAudioTime = now + 0.04;
            } else if (this.nextAudioTime < now) {
              this.nextAudioTime = now + 0.02;
            }
            src.start(this.nextAudioTime);
            this.nextAudioTime += buf.duration;
          } catch {
            this.audioFailed("音频格式不受支持");
          } finally {
            data.close();
          }
        },
        error: () => { if (decoder === this.audioDecoder) this.audioFailed("音频解码失败"); },
      });
      this.audioDecoder = decoder;
      this.audioDecoder.configure({
        codec: "opus",
        sampleRate: 48000,
        numberOfChannels: 2,
      });
    }

    try {
      this.audioDecoder.decode(
        new EncodedAudioChunk({
          type: "key",
          timestamp: performance.now() * 1000,
          data: opusBytes,
        }),
      );
    } catch {
      this.audioFailed("音频解码失败");
    }
  }
}
