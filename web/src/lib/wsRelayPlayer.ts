import { SecureRelay } from "../lib/secureRelay";
import { RelayAudioKind, RelayAV1Flag, RelayControlKind, RelayHEVCFlag, RelayInputKind, RelayVideoHeader, RelayVideoKind } from "./wsRelayProtocol.ts";
import { RelayDelay } from "./routeTelemetry";
import { RelaySender } from "./wsRelaySender";
import { type MessageKey, tr } from "../i18n/index.ts";
import { fetchWSTicket } from "./api";
import { getWsBaseUrl } from "./platform";
import { WSRelayAudioOutput } from "./wsRelayAudio";
import { RelayVideo, type VideoEvent } from "./wsRelayVideo";

interface WSRelayStats {
  fps: number | null;
  receivedFps: number | null;
  decodedFps: number | null;
  presentationSource: "canvas";
  videoKbps: number;
  audioKbps: number;
  codec: string;
  rttMs: number | null;
  rttFresh: boolean;
  decodeBacklog: boolean;
  decodeP50Ms?: number | null;
  decodeP95Ms?: number | null;
}

type RelayError = "pairMismatch" | "relayUnavailable" | "relayTicketFailed" |
  "fixedShareUnsupported" | "webCodecsUnsupported" | "relayHttpsRequired";

interface WSRelayPlayerOptions {
  endpointKey: CryptoKey;
  sessionId: string;
  canvas: HTMLCanvasElement | null;
  replaceCanvas: () => HTMLCanvasElement | null;
  fixedProfile: boolean;
  allowSoftwareAV1: boolean;
  onRelayCodecFailure: (codec: string) => void;
  onChromaFailure: () => void;
  audioEnabled: boolean;
  onOpen?: () => void;
  onFirstFrame?: () => void;
  onPacket?: (bytes: number, video: boolean) => void;
  onFrame?: () => void;
  onControlMessage?: (rawText: string) => void;
  onStats?: (stats: WSRelayStats) => void;
  onAudioBlocked?: (message: MessageKey, autoplayBlocked?: boolean) => void;
  onAudioGestureWait?: (waiting: boolean) => void;
  onError?: (message: string, reason: RelayError) => void;
  onClose?: () => void;
}

// Each HTMLCanvasElement can only call transferControlToOffscreen() once.
const transferredCanvases = new WeakSet<HTMLCanvasElement>();

export class WSRelayPlayer {
  private ws: SecureRelay | null = null;
  private handshake = new AbortController();
  private handshakeTimer: number | null = null;
  private videoWorker: Worker | null = null;
  private video?: RelayVideo;
  private failedCodec = "";
  private firstFrameFired = false;
  private forced2D = false;
  private closed = false;

  private audio: WSRelayAudioOutput;

  private sender = new RelaySender();
  private textDecoder = new TextDecoder();

  private receivedCount = 0;
  private decodedCount = 0;
  private frameCount = 0;
  private byteCount = 0;
  private audioBytes = 0;
  private statsTimer: number | null = null;
  private pingTimer: number | null = null;
  readonly delay = new RelayDelay();
  private lastPingAck = -1;
  private decodeBacklog = false;
  private activeCodecLabel = "";
  private pendingDecodeAt: number | null = null;
  private decodeSamples: number[] = [];

  constructor(private opts: WSRelayPlayerOptions) {
    this.audio = new WSRelayAudioOutput(opts.audioEnabled, opts.onAudioBlocked, opts.onAudioGestureWait);
    this.attachVideo(opts.canvas);
    this.handshakeTimer = window.setTimeout(() => this.failConnect("relayUnavailable"), 10_000);
    void this.openSocket();
  }

  private attachVideo(canvas: HTMLCanvasElement | null) {
    // A transferred canvas is permanently owned by its worker, even after
    // termination. Only a NEW relay replaces it. The warm standby keeps it.
    if (canvas && transferredCanvases.has(canvas)) canvas = this.opts.replaceCanvas();
    if (!canvas) {
      queueMicrotask(() => this.onVideoEvent("render.failed"));
      return;
    }
    if (typeof Worker !== "undefined" && typeof VideoDecoder !== "undefined" &&
        typeof canvas.transferControlToOffscreen === "function") {
      let worker: Worker | undefined;
      try {
        worker = new Worker(new URL("./wsRelayWorker.ts", import.meta.url), { type: "module" });
        const offscreen = canvas.transferControlToOffscreen();
        transferredCanvases.add(canvas);
        worker.onmessage = (event: MessageEvent<VideoEvent>) => {
          if (this.videoWorker === worker) this.onVideoEvent(event.data);
        };
        worker.onerror = event => {
          if (this.videoWorker !== worker) return;
          event.preventDefault();
          // Worker loading failures do not imply WebGL is unavailable.
          this.onVideoEvent("unsupported");
        };
        worker.postMessage({ canvas: offscreen, allowSoftwareAV1: this.opts.allowSoftwareAV1 }, [offscreen]);
        this.videoWorker = worker;
        return;
      } catch {
        worker?.terminate();
        if (transferredCanvases.has(canvas)) canvas = this.opts.replaceCanvas();
      }
    }
    this.useMainThread(canvas);
  }

  private useMainThread(canvas: HTMLCanvasElement | null, force2D = false) {
    this.forced2D = force2D;
    if (canvas) {
      try {
        this.video = new RelayVideo(canvas, this.onVideoEvent, force2D, this.opts.allowSoftwareAV1);
        return;
      } catch { /* Report failure after the player has been registered. */ }
    }
    queueMicrotask(() => this.onVideoEvent(canvas ? "render.failed" : "unsupported"));
  }

  private onVideoEvent = (event: VideoEvent) => {
    if (this.closed) return;
    if (event === "decoded") {
      this.decodedCount++;
    } else if (event === "presented") {
      this.failedCodec = "";
      this.frameCount++;
      if (this.pendingDecodeAt !== null) {
        const dt = Math.max(0, performance.now() - this.pendingDecodeAt);
        this.pendingDecodeAt = null;
        this.decodeSamples.push(dt);
        if (this.decodeSamples.length > 64) this.decodeSamples.shift();
      }
      this.opts.onFrame?.();
      if (!this.firstFrameFired) {
        this.firstFrameFired = true;
        this.opts.onFirstFrame?.();
      }
    } else if (event === "av1.backlog") {
      this.decodeBacklog = true;
    } else if (event === "keyframe.req") {
      this.sendCtrl(JSON.stringify({ type: "keyframe.req" }));
    } else if (event === "chroma.failed" && !this.opts.fixedProfile) {
      this.opts.onChromaFailure();
    } else if (event === "codec.failed" || event === "av1.failed" || event === "chroma.failed") {
      // Mobile shares use one encoder for all viewers. A per-viewer
      // preference cannot change the format of an existing share.
      if (this.opts.fixedProfile) {
        this.failConnect("fixedShareUnsupported");
      } else {
        // A worker may report a failure after a newer packet has arrived.
        const codec = event === "av1.failed" ? "AV1" : "H.265";
        if (this.failedCodec === codec) return;
        this.failedCodec = codec;
        this.opts.onRelayCodecFailure(codec);
      }
    } else if (this.videoWorker || (event === "render.failed" && !this.forced2D)) {
      // A canvas cannot change context types. Skip the failing WebGL path
      // on its replacement, keeping the existing socket and audio output.
      this.videoWorker?.terminate();
      this.videoWorker = null;
      this.video?.close();
      this.video = undefined;
      this.useMainThread(this.opts.replaceCanvas(), event === "render.failed");
      this.sendCtrl(JSON.stringify({ type: "keyframe.req" }));
    } else {
      // A terminal decoder/render error must also stop receiving media.
      this.failConnect(window.isSecureContext ? "webCodecsUnsupported" : "relayHttpsRequired");
    }
  };

  setAudioEnabled(on: boolean): void {
    this.audio.setEnabled(on);
  }

  unlockAudio(): boolean {
    return this.audio.unlock();
  }

  async captureFrame(): Promise<VideoFrame | null> {
    if (this.closed) return null;
    const worker = this.videoWorker;
    if (!worker) return this.video?.captureFrame() ?? null;
    return new Promise(resolve => {
      const { port1, port2 } = new MessageChannel();
      const finish = (frame: VideoFrame | null) => {
        window.clearTimeout(timer);
        port1.close();
        if (this.closed || this.videoWorker !== worker) {
          frame?.close();
          resolve(null);
        } else resolve(frame);
      };
      const timer = window.setTimeout(() => finish(null), 1500);
      port1.onmessage = event => finish(event.data);
      port1.onmessageerror = () => finish(null);
      try {
        worker.postMessage({ capture: port2 }, [port2]);
      } catch {
        port2.close();
        finish(null);
      }
    });
  }

  get bufferedAmount() { return this.ws?.bufferedAmount ?? 0; }

  sendCtrl(message: string | Uint8Array): boolean {
    return this.sender.send(this.ws, RelayControlKind, message);
  }

  sendInputBinary(payload: Uint8Array): boolean {
    return this.sender.send(this.ws, RelayInputKind, payload);
  }

  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.handshake.abort();
    this.clearHandshakeTimer();
    this.videoWorker?.terminate();
    this.videoWorker = null;
    this.video?.close();
    this.video = undefined;
    if (this.statsTimer !== null) {
      window.clearInterval(this.statsTimer);
      this.statsTimer = null;
    }
    if (this.pingTimer !== null) {
      window.clearInterval(this.pingTimer);
      this.pingTimer = null;
    }
    if (this.ws) {
      this.ws.onready = null;
      this.ws.onopen = null;
      this.ws.onmessage = null;
      this.ws.onerror = null;
      this.ws.onclose = null;
      this.ws.close();
      this.ws = null;
    }
    this.audio.dispose();
  }

  private clearHandshakeTimer() {
    if (this.handshakeTimer !== null) window.clearTimeout(this.handshakeTimer);
    this.handshakeTimer = null;
  }

  private failConnect(reason: RelayError) {
    if (this.closed) return;
    this.close();
    this.opts.onError?.(tr(reason), reason);
  }

  private async openSocket(): Promise<void> {
    let ticket = "";
    try {
      const res = await fetchWSTicket(this.handshake.signal);
      if (this.closed) return;
      ticket = res.ticket || "";
    } catch {
      ticket = "";
    }
    if (this.closed) return;
    if (!ticket) {
      this.failConnect("relayTicketFailed");
      return;
    }
    const url = `${getWsBaseUrl()}/ws/relay?ticket=${encodeURIComponent(ticket)}&session_id=${encodeURIComponent(this.opts.sessionId)}&role=controller`;
    let ws: SecureRelay;
    try {
      ws = new SecureRelay(url, "desktop/" + this.opts.sessionId, this.opts.endpointKey);
    } catch {
      this.failConnect("relayUnavailable");
      return;
    }
    this.ws = ws;
    let opened = false;

    ws.onopen = () => {
      if (this.closed) return;
      opened = true;
      this.clearHandshakeTimer();
    };
    ws.onready = () => {
      if (this.closed) return;
      this.startStatsLoop();
      this.opts.onOpen?.();
    };

    ws.onmessage = (ev) => {
      if (this.closed || !(ev.data instanceof ArrayBuffer)) return;
      const bytes = new Uint8Array(ev.data);
      if (bytes.length < 2) return;
      const kind = bytes[0];
      if (kind === RelayVideoKind) {
        if (bytes.length > RelayVideoHeader) {
          this.receivedCount++;
          this.byteCount += bytes.length - RelayVideoHeader;
          this.opts.onPacket?.(bytes.length - RelayVideoHeader, true);
        }
        this.handleVideoFrame(bytes);
      } else if (kind === RelayAudioKind) {
        this.audioBytes += bytes.length - 1;
        this.opts.onPacket?.(bytes.length - 1, false);
        try {
          this.audio.decodeFrame(bytes.subarray(1));
        } catch {
          this.audio.setEnabled(false);
          this.opts.onAudioBlocked?.("audioDecodingUnavailable");
        }
      } else if (kind === RelayControlKind) {
        const text = this.textDecoder.decode(bytes.subarray(1));
        try {
          const parsed = JSON.parse(text) as { type?: string; ts?: number };
          if (parsed.type === "relay.pong" && typeof parsed.ts === "number") {
            const now = performance.now();
            const rtt = Math.round(now - parsed.ts);
            if (rtt >= 0 && rtt < 60000 && parsed.ts > this.lastPingAck) {
              this.lastPingAck = parsed.ts;
              this.delay.record(rtt, now);
            }
            return;
          }
        } catch {
          // forward non-JSON or unrecognized control payloads
        }
        this.opts.onControlMessage?.(text);
      }
    };

    ws.onerror = (authentication) => {
      if (this.closed) return;
      if (authentication) return this.failConnect("pairMismatch");
      if (!opened) this.failConnect("relayUnavailable");
      else {
        this.close();
        this.opts.onClose?.();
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
    let sampledAck = -1;
    let wasHidden = document.hidden;
    this.statsTimer = window.setInterval(() => {
      const now = performance.now();
      const dt = Math.max(0.1, (now - lastTs) / 1000);
      lastTs = now;
      // One complete video message, one decoded output, and one successful
      // canvas paint are distinct events. Ignore background pauses.
      const fresh = !wasHidden && !document.hidden && dt <= 3;
      wasHidden = document.hidden;
      const fps = fresh ? Math.round(this.frameCount / dt) : null;
      const receivedFps = fresh ? Math.round(this.receivedCount / dt) : null;
      const decodedFps = fresh ? Math.round(this.decodedCount / dt) : null;
      const videoKbps = (this.byteCount * 8) / dt / 1000;
      const audioKbps = (this.audioBytes * 8) / dt / 1000;
      this.audioBytes = 0;
      this.frameCount = this.decodedCount = this.receivedCount = 0;
      this.byteCount = 0;
      let decodeP50Ms: number | null = null;
      let decodeP95Ms: number | null = null;
      if (this.decodeSamples.length > 0) {
        const sorted = [...this.decodeSamples].sort((a, b) => a - b);
        const pct = (p: number) => Math.round(sorted[Math.max(0, Math.min(sorted.length - 1, Math.ceil((p * sorted.length) / 100) - 1))] * 10) / 10;
        decodeP50Ms = pct(50);
        decodeP95Ms = pct(95);
      }
      this.opts.onStats?.({
        fps, receivedFps, decodedFps, presentationSource: "canvas",
        videoKbps,
        audioKbps,
        codec: this.activeCodecLabel,
        decodeBacklog: this.decodeBacklog,
        decodeP50Ms,
        decodeP95Ms,
        rttFresh: this.lastPingAck !== sampledAck,
        // Pings run every two seconds. Discard stale RTT after three intervals.
        rttMs: this.delay.recent(now),
      });
      sampledAck = this.lastPingAck;
      this.decodeBacklog = false;
    }, 1000);
    this.sendCtrl(JSON.stringify({ type: "relay.ping", ts: performance.now() }));
    this.pingTimer = window.setInterval(() => {
      this.sendCtrl(JSON.stringify({ type: "relay.ping", ts: performance.now() }));
    }, 2000);
  }

  private handleVideoFrame(bytes: Uint8Array<ArrayBuffer>): void {
    if (bytes.length <= RelayVideoHeader) return;
    if (this.pendingDecodeAt === null) this.pendingDecodeAt = performance.now();
    this.activeCodecLabel = bytes[1] & RelayAV1Flag ? "AV1" : bytes[1] & RelayHEVCFlag ? "H.265" : "H.264";
    if (this.videoWorker) {
      // The full binary WebSocket message is exclusively owned here. Move
      // its backing store, including the 6-byte header, without a JS copy.
      this.videoWorker.postMessage(bytes.buffer, [bytes.buffer]);
    } else {
      this.video?.push(bytes);
    }
  }
}
