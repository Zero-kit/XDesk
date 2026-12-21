import { type MessageKey, tr } from "../i18n/index.ts";
import { fetchWSTicket } from "./api";
import { getWsBaseUrl } from "./platform";
import { WSRelayAudioOutput } from "./wsRelayAudio";
import {
  extractAvcCodecFromAnnexB,
  extractHevcCodecFromAnnexB,
  VIDEO_WORKER_CODE,
} from "./wsRelayCodec";
import { WebGL2FrameRenderer } from "./wsRelayWebGL";

interface WSRelayStats {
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
  onAudioBlocked?: (message: MessageKey, autoplayBlocked?: boolean) => void;
  onError?: (message: string) => void;
  onClose?: () => void;
}

// Each HTMLCanvasElement can only call transferControlToOffscreen() once.
const transferredCanvases = new WeakSet<HTMLCanvasElement>();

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

  private audio: WSRelayAudioOutput;

  private encoder = new TextEncoder();
  private textDecoder = new TextDecoder();
  private sendBuf = new Uint8Array(2048);

  private frameCount = 0;
  private byteCount = 0;
  private audioBytes = 0;
  private statsTimer: number | null = null;
  private pingTimer: number | null = null;
  private lastRttMs: number | null = null;
  private lastPongAt = 0;
  private activeCodecLabel = "";

  constructor(private opts: WSRelayPlayerOptions) {
    this.audio = new WSRelayAudioOutput(opts.audioEnabled, opts.onAudioBlocked);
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
              ? tr("relayHttpsRequired")
              : tr("webCodecsUnsupported");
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
    this.audio.setEnabled(on);
  }

  unlockAudio(): boolean {
    return this.audio.unlock();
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

  get bufferedAmount() { return this.ws?.bufferedAmount ?? 0; }

  sendCtrl(jsonText: string): boolean {
    return this.sendPacket(0x03, jsonText);
  }

  sendInputBinary(payload: Uint8Array): void {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN || payload.byteLength === 0) return;
    const total = 1 + payload.byteLength;
    if (total <= this.sendBuf.length) {
      this.sendBuf[0] = 0x04;
      this.sendBuf.set(payload, 1);
      this.ws.send(this.sendBuf.subarray(0, total));
    } else {
      const pkt = new Uint8Array(total);
      pkt[0] = 0x04;
      pkt.set(payload, 1);
      this.ws.send(pkt);
    }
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
    this.audio.dispose();
  }

  private connect(): void {
    void this.openSocket();
  }

  private async openSocket(): Promise<void> {
    let ticket = "";
    try {
      const res = await fetchWSTicket();
      ticket = res.ticket || "";
    } catch {
      ticket = "";
    }
    if (this.closed) return;
    if (!ticket) {
      this.opts.onError?.(tr("relayTicketFailed"));
      this.close();
      this.opts.onClose?.();
      return;
    }
    const url = `${getWsBaseUrl()}/ws/relay?ticket=${encodeURIComponent(ticket)}&session_id=${encodeURIComponent(this.opts.sessionId)}&role=controller`;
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
        try {
          this.audio.decodeFrame(bytes.subarray(1));
        } catch {
          this.audio.setEnabled(false);
          this.opts.onAudioBlocked?.("audioDecodingUnavailable");
        }
      } else if (kind === 0x03) {
        const text = this.textDecoder.decode(bytes.subarray(1));
        try {
          const parsed = JSON.parse(text) as { type?: string; ts?: number };
          if (parsed.type === "relay.pong" && typeof parsed.ts === "number") {
            const rtt = Math.round(performance.now() - parsed.ts);
            if (rtt >= 0 && rtt < 60000) {
              this.lastRttMs = rtt;
              this.lastPongAt = performance.now();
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
        this.opts.onError?.(tr("relayUnavailable"));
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
        // Pings run every two seconds. Discard stale RTT after three intervals.
        rttMs: now - this.lastPongAt < 6000 ? this.lastRttMs : null,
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
          ? tr("relayHttpsRequired")
          : tr("webCodecsUnsupported");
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
}
