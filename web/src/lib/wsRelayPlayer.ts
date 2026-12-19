import { getStoredToken } from "./api";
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
        // HEVC SPS NAL unit (type 33)
        if (nalType === 33) {
          // Skip 2-byte NAL header + 1-byte sps_vps_id / max_sub_layers / temporal_id_nesting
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
  private canvas: HTMLCanvasElement | null;
  private ctx: CanvasRenderingContext2D | null = null;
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
    this.canvas = opts.canvas;
    this.ctx = opts.canvas?.getContext("2d", { alpha: false, desynchronized: true }) ?? null;
    this.audioEnabled = opts.audioEnabled;
    this.connect();
  }

  setCanvas(canvas: HTMLCanvasElement | null): void {
    this.canvas = canvas;
    this.ctx = canvas?.getContext("2d", { alpha: false, desynchronized: true }) ?? null;
  }

  setAudioEnabled(on: boolean): void {
    this.audioEnabled = on;
    if (!on) this.releaseAudio();
  }

  // Called directly from the user's click, before the first remote packet.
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
        this.audioCtx = new Ctx({ sampleRate: 48000 });
        this.gainNode = this.audioCtx.createGain();
        this.gainNode.connect(this.audioCtx.destination);
        this.nextAudioTime = this.audioCtx.currentTime + 0.02;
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
    const token = getStoredToken();
    const url = `${getWsBaseUrl()}/ws/relay?token=${encodeURIComponent(token)}&session_id=${encodeURIComponent(this.opts.sessionId)}&role=controller`;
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
        // Coalesce burst-decoded frames into a single paint per display vsync.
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
              if (this.canvas && this.ctx) {
                const w = latest.displayWidth || latest.codedWidth;
                const h = latest.displayHeight || latest.codedHeight;
                if (w > 0 && h > 0 && (this.canvas.width !== w || this.canvas.height !== h)) {
                  this.canvas.width = w;
                  this.canvas.height = h;
                }
                this.ctx.drawImage(latest, 0, 0, this.canvas.width, this.canvas.height);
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

    if (!this.gotKeyframe && !isKey) {
      return;
    }

    this.activeCodecLabel = isAV1 ? "AV1" : isHEVC ? "H.265" : "H.264";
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
      // Severe decode backlog: drop to next IDR.
      this.gotKeyframe = false;
      const now = performance.now();
      if (now - this.lastKeyframeReqAt >= 500) {
        this.lastKeyframeReqAt = now;
        this.sendCtrl(JSON.stringify({ type: "keyframe.req" }));
      }
      return;
    }
    if (!isKey && dec.decodeQueueSize > 6) {
      // Mild TCP burst backlog: request a fresh IDR without freezing current GOP playback.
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
            const buf = this.audioCtx.createBuffer(channels, frames, data.sampleRate || 48000);
            for (let ch = 0; ch < channels; ch++) {
              data.copyTo(buf.getChannelData(ch), { planeIndex: ch, format: "f32-planar" });
            }
            const src = this.audioCtx.createBufferSource();
            src.buffer = buf;
            src.connect(this.gainNode);
            const now = this.audioCtx.currentTime;
            if (this.nextAudioTime - now > 0.15) {
              // Smoothly pull scheduling cursor back instead of dropping packets abruptly.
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
