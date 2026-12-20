export function extractAvcCodecFromAnnexB(data: Uint8Array): string {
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

export function extractHevcCodecFromAnnexB(data: Uint8Array): string {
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

export const VIDEO_WORKER_CODE = `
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
