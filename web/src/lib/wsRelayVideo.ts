import { RelayAV1Flag, RelayHEVCFlag, RelayKeyframeFlag, RelayVideoHeader } from "./wsRelayProtocol.ts";
import { extractAvcCodecFromAnnexB, extractHevcCodecFromAnnexB, WS_DECODE_BACKLOG, WS_KEY_RETRY_MS } from "./wsRelayCodec.ts";
import { av1FrameCodec } from "./av1.ts";
import { WebGL2FrameRenderer } from "./wsRelayWebGL.ts";

export type VideoEvent = "decoded" | "presented" | "keyframe.req" | "codec.failed" | "av1.failed" | "av1.backlog" | "chroma.failed" | "unsupported" | "render.failed";

type Canvas = HTMLCanvasElement | OffscreenCanvas;
type Notify = (event: VideoEvent) => void;

// The main-thread fallback and the OffscreenCanvas worker share the same
// decoder, recovery policy and presentation clock.
export class RelayVideo {
  private decoder?: VideoDecoder;
  private codec = "";
  private defaultDecoderFor = "";
  private allowSoftwareAV1: boolean;
  private startup?: EncodedVideoChunk[];
  private lastKeyRequest = -Infinity;
  private backlogSince?: number;
  private pending?: VideoFrame;
  private presentedFrame?: VideoFrame;
  private scheduled?: number;
  private closed = false;
  private gl?: WebGL2FrameRenderer;
  private ctx?: CanvasRenderingContext2D | OffscreenCanvasRenderingContext2D;
  private canvas: Canvas;
  private notify: Notify;

  constructor(canvas: Canvas, notify: Notify, force2D = false, allowSoftwareAV1 = false) {
    this.allowSoftwareAV1 = allowSoftwareAV1;
    this.canvas = canvas;
    this.notify = notify;
    let gl;
    try {
      if (!force2D) gl = canvas.getContext("webgl2", {
        alpha: false, antialias: false, depth: false, stencil: false, desynchronized: true,
        powerPreference: "high-performance", preserveDrawingBuffer: false,
      });
    } catch { /* 2D is still usable if WebGL was disabled. */ }
    if (gl) {
      this.gl = new WebGL2FrameRenderer(gl);
      canvas.addEventListener("webglcontextlost", this.renderFailed);
    } else {
      const ctx = canvas.getContext("2d", { alpha: false, desynchronized: true });
      if (!ctx) throw new Error("Unavailable video canvas");
      this.ctx = ctx;
    }
  }

  private reset() {
    const previous = this.decoder;
    this.decoder = undefined;
    if (previous && previous.state !== "closed") previous.close();
    this.pending?.close();
    this.pending = undefined;
    this.startup = undefined;
    this.backlogSince = undefined;
    this.codec = "";
  }

  private renderFailed = () => {
    if (this.closed) return;
    this.close();
    this.notify("render.failed");
  };

  close() {
    if (this.closed) return;
    this.closed = true;
    if (this.gl) this.canvas.removeEventListener("webglcontextlost", this.renderFailed);
    this.reset();
    this.presentedFrame?.close();
    this.presentedFrame = undefined;
    if (this.scheduled !== undefined) {
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(this.scheduled);
      else clearTimeout(this.scheduled);
    }
    this.gl?.dispose();
  }

  captureFrame(): VideoFrame | null {
    return this.presentedFrame?.clone() ?? null;
  }

  private requestKeyframe() {
    const now = performance.now();
    if (now - this.lastKeyRequest >= WS_KEY_RETRY_MS) {
      this.lastKeyRequest = now;
      this.notify("keyframe.req");
    }
  }

  private recover(failure?: "codec.failed" | "av1.failed" | "chroma.failed") {
    this.reset();
    if (failure) {
      // The default decoder failing on an advanced profile says nothing about AVC 4:2:0 hardware.
      this.defaultDecoderFor = "";
      this.notify(failure);
    }
    this.requestKeyframe();
  }

  private paint = () => {
    this.scheduled = undefined;
    const frame = this.pending;
    this.pending = undefined;
    if (!frame) return;
    try {
      const w = frame.displayWidth || frame.codedWidth;
      const h = frame.displayHeight || frame.codedHeight;
      const canvas = this.canvas;
      if (canvas.width !== w) canvas.width = w;
      if (canvas.height !== h) canvas.height = h;
      if (this.gl) this.gl.draw(frame, w, h);
      else this.ctx!.drawImage(frame, 0, 0, w, h);
      this.presentedFrame?.close();
      this.presentedFrame = frame;
    } catch {
      frame.close();
      this.renderFailed();
      return;
    }
    if (!this.closed) this.notify("presented");
  };

  private configure(codec: string, first: EncodedVideoChunk) {
    this.reset();
    const tryHardware = this.defaultDecoderFor !== codec;
    // Some WebViews reject "prefer-hardware" even though the platform
    // default can decode AVC. Hold only the startup window until first output.
    if (tryHardware && (codec.startsWith("avc1.") || (this.allowSoftwareAV1 && codec.startsWith("av01.")))) {
      this.startup = [first];
    }
    const decoder = new VideoDecoder({
      output: frame => {
        if (this.closed || this.decoder !== decoder) {
          frame.close();
          return;
        }
        this.startup = undefined;
        // Older output can be replaced before the next animation frame.
        this.notify("decoded");
        this.pending?.close();
        this.pending = frame;
        if (this.scheduled === undefined) {
          this.scheduled = typeof requestAnimationFrame === "function"
            ? requestAnimationFrame(this.paint) : setTimeout(this.paint, 0);
        }
      },
      error: error => {
        if (!this.closed && this.decoder === decoder) this.decoderError(error);
      },
    });
    this.decoder = decoder;
    this.codec = codec;
    decoder.configure({ codec, optimizeForLatency: true, hardwareAcceleration: tryHardware ? "prefer-hardware" : "no-preference" });
  }

  private decoderError(error: unknown) {
    const replay = this.startup;
    if (replay) {
      this.defaultDecoderFor = this.codec;
      try {
        this.configure(this.codec, replay[0]);
        for (const chunk of replay) this.decoder!.decode(chunk);
        return;
      } catch (retryError) {
        error = retryError;
      }
    }
    // The host's High 4:4:4 Predictive AVC stream uses profile_idc 244.
    if (this.codec.startsWith("avc1.f4")) {
      this.recover("chroma.failed");
    } else if (this.codec.startsWith("av01.")) {
      this.recover("av1.failed");
    } else if (this.codec.startsWith("hvc1.")) {
      this.recover("codec.failed");
    } else if (error instanceof DOMException && error.name === "NotSupportedError") {
      this.reset();
      this.notify("unsupported");
    } else {
      this.recover();
    }
  }

  // One complete WebSocket packet. Do not clone the Annex-B payload.
  push(packet: Uint8Array<ArrayBuffer>) {
    if (this.closed || packet.length <= RelayVideoHeader) return;
    if (typeof VideoDecoder === "undefined" || typeof EncodedVideoChunk === "undefined") {
      this.notify("unsupported");
      return;
    }
    const flags = packet[1];
    const key = !!(flags & RelayKeyframeFlag);
    const hevc = !!(flags & RelayHEVCFlag);
    const av1 = !!(flags & RelayAV1Flag);
    if (av1 && !this.allowSoftwareAV1 && this.decoder?.state === "configured" && this.codec.startsWith("av01.")) {
      // A burst of packets delivered in one task is not evidence of a slow
      // decoder. Count only queues which build up over several frame times.
      if (this.decoder.decodeQueueSize < 2) this.backlogSince = undefined;
      else {
        const now = performance.now();
        this.backlogSince ??= now;
        if (this.decoder.decodeQueueSize >= WS_DECODE_BACKLOG && now - this.backlogSince >= 30) {
          this.notify("av1.backlog");
        }
      }
    }
    if (this.decoder && (this.decoder.state !== "configured" || this.decoder.decodeQueueSize >= WS_DECODE_BACKLOG)) {
      this.reset();
    }
    if (!key && !this.decoder) {
      this.requestKeyframe();
      return;
    }
    const data = packet.subarray(RelayVideoHeader);
    try {
      const tsMs = new DataView(packet.buffer, packet.byteOffset, 6).getUint32(2);
      const chunk = new EncodedVideoChunk({ type: key ? "key" : "delta", timestamp: tsMs * 1000, data });
      if (key) {
        const codec = av1 ? av1FrameCodec(data) ?? (this.codec.startsWith("av01.") ? this.codec : "av01.0.08M.08")
          : hevc ? extractHevcCodecFromAnnexB(data) : extractAvcCodecFromAnnexB(data);
        if (codec !== this.codec) this.configure(codec, chunk);
        else if (this.startup) this.startup = [chunk];
      } else if (this.startup) {
        if (this.startup.length < WS_DECODE_BACKLOG) this.startup.push(chunk);
        else this.startup = undefined;
      }
      this.decoder!.decode(chunk);
    } catch (error) {
      this.decoderError(error);
    }
  }
}
