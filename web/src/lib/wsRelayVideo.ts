import { extractAvcCodecFromAnnexB, extractHevcCodecFromAnnexB, WS_DECODE_BACKLOG, WS_KEY_RETRY_MS } from "./wsRelayCodec.ts";
import { av1Main } from "./videoNegotiation.ts";
import { WebGL2FrameRenderer } from "./wsRelayWebGL.ts";

export type VideoEvent = "presented" | "keyframe.req" | "codec.failed" | "chroma.failed" | "unsupported" | "render.failed";

type Canvas = HTMLCanvasElement | OffscreenCanvas;
type Notify = (event: VideoEvent) => void;

// The main-thread fallback and the OffscreenCanvas worker share the same
// decoder, recovery policy and presentation clock.
export class RelayVideo {
  private decoder?: VideoDecoder;
  private codec = "";
  private useDefaultDecoder = false;
  private startup?: EncodedVideoChunk[];
  private lastKeyRequest = -Infinity;
  private pending?: VideoFrame;
  private scheduled?: number;
  private closed = false;
  private gl?: WebGL2FrameRenderer;
  private ctx?: CanvasRenderingContext2D | OffscreenCanvasRenderingContext2D;
  private canvas: Canvas;
  private notify: Notify;

  constructor(canvas: Canvas, notify: Notify, force2D = false) {
    this.canvas = canvas;
    this.notify = notify;
    let gl;
    try {
      if (!force2D) gl = canvas.getContext("webgl2", {
        alpha: false, antialias: false, depth: false, stencil: false, desynchronized: true,
        powerPreference: "high-performance", preserveDrawingBuffer: true,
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
    if (this.scheduled !== undefined) {
      if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(this.scheduled);
      else clearTimeout(this.scheduled);
    }
    this.gl?.dispose();
  }

  private requestKeyframe() {
    const now = performance.now();
    if (now - this.lastKeyRequest >= WS_KEY_RETRY_MS) {
      this.lastKeyRequest = now;
      this.notify("keyframe.req");
    }
  }

  private recover(failure?: "codec.failed" | "chroma.failed") {
    this.reset();
    if (failure) {
      // The default decoder failing on an advanced profile says nothing about AVC 4:2:0 hardware.
      this.useDefaultDecoder = false;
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
    } catch {
      this.renderFailed();
      return;
    } finally {
      frame.close();
    }
    if (!this.closed) this.notify("presented");
  };

  private configure(codec: string, first: EncodedVideoChunk) {
    this.reset();
    const tryHardware = !this.useDefaultDecoder;
    // Some WebViews reject "prefer-hardware" even though the platform
    // default can decode AVC. Hold only the startup window until first output.
    if (tryHardware && !codec.startsWith("hvc1.")) this.startup = [first];
    const decoder = new VideoDecoder({
      output: frame => {
        if (this.closed || this.decoder !== decoder) {
          frame.close();
          return;
        }
        this.startup = undefined;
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
      this.useDefaultDecoder = true;
      try {
        this.configure(this.codec, replay[0]);
        for (const chunk of replay) this.decoder!.decode(chunk);
        return;
      } catch (retryError) {
        error = retryError;
      }
    }
    const advanced = this.codec.startsWith("hvc1.") || this.codec.startsWith("av01.");
    // The host's High 4:4:4 Predictive AVC stream uses profile_idc 244.
    if (this.codec.startsWith("avc1.f4")) {
      this.recover("chroma.failed");
    } else if (!advanced && error instanceof DOMException && error.name === "NotSupportedError") {
      this.reset();
      this.notify("unsupported");
    } else {
      this.recover(advanced ? "codec.failed" : undefined);
    }
  }

  // One complete WebSocket packet. Do not clone the Annex-B payload.
  push(packet: Uint8Array<ArrayBuffer>) {
    if (this.closed || packet.length <= 6) return;
    if (typeof VideoDecoder === "undefined" || typeof EncodedVideoChunk === "undefined") {
      this.notify("unsupported");
      return;
    }
    const flags = packet[1];
    const key = !!(flags & 1);
    const hevc = !!(flags & 2);
    const av1 = !!(flags & 4);
    if (this.decoder && (this.decoder.state !== "configured" || this.decoder.decodeQueueSize >= WS_DECODE_BACKLOG)) {
      this.reset();
    }
    if (!key && !this.decoder) {
      this.requestKeyframe();
      return;
    }
    const data = packet.subarray(6);
    try {
      const tsMs = new DataView(packet.buffer, packet.byteOffset, 6).getUint32(2);
      const chunk = new EncodedVideoChunk({ type: key ? "key" : "delta", timestamp: tsMs * 1000, data });
      if (key) {
        const codec = av1 ? av1Main : hevc ? extractHevcCodecFromAnnexB(data) : extractAvcCodecFromAnnexB(data);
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
