import { type MessageKey } from "../i18n/index.ts";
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
      const rr = r || l;
      const queued = (this.writeIdx - this.readIdx) & this.mask;
      const start = Math.max(0, l.length - 6144);
      const n = l.length - start;
      if (queued + n > 6144) {
        const keep = Math.min(queued, 1920, 6144 - n);
        this.readIdx = (this.writeIdx - keep) & this.mask;
      }
      for (let i = start; i < l.length; i++) {
        this.left[this.writeIdx] = l[i];
        this.right[this.writeIdx] = rr[i] ?? l[i];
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

export class WSRelayAudioOutput {
  private audioDecoder: AudioDecoder | null = null;
  private audioCtx: AudioContext | null = null;
  private gainNode: GainNode | null = null;
  private workletNode: AudioWorkletNode | null = null;
  private workletReady = false;
  private nextAudioTime = 0;
  private autoplayTimer?: number;
  private resumeAttempt = 0;
  private enabled: boolean;
  private closed = false;

  constructor(
    initialEnabled: boolean,
    private onBlocked?: (message: MessageKey, autoplayBlocked?: boolean) => void,
    private onGestureWait?: (waiting: boolean) => void,
  ) {
    this.enabled = initialEnabled;
  }

  setEnabled(on: boolean): void {
    this.enabled = on;
    if (!on) this.release();
  }

  private initWorklet(ctx: AudioContext, gain: GainNode): void {
    if (typeof AudioWorkletNode === "undefined" || !ctx.audioWorklet) return;
    const blob = new Blob([AUDIO_WORKLET_CODE], { type: "application/javascript" });
    const url = URL.createObjectURL(blob);
    void ctx.audioWorklet
      .addModule(url)
      .then(() => {
        URL.revokeObjectURL(url);
        if (this.closed || this.audioCtx !== ctx || !this.enabled) return;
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

  unlock(): boolean {
    if (this.closed) return false;
    this.enabled = true;
    try {
      if (typeof AudioDecoder === "undefined" || typeof EncodedAudioChunk === "undefined") {
        this.fail("relayAudioUnsupported");
        return false;
      }
      if (!this.audioCtx) {
        const Ctx =
          window.AudioContext ||
          (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
        this.audioCtx = new Ctx({ sampleRate: 48000, latencyHint: "interactive" });
        this.gainNode = this.audioCtx.createGain();
        this.gainNode.connect(this.audioCtx.destination);
        this.nextAudioTime = this.audioCtx.currentTime + 0.02;
        this.initWorklet(this.audioCtx, this.gainNode);
      }
      const ctx = this.audioCtx;
      if (ctx.state === "suspended") {
        const attempt = ++this.resumeAttempt;
        window.clearTimeout(this.autoplayTimer);
        const blocked = () => {
          if (attempt !== this.resumeAttempt || ctx !== this.audioCtx) return;
          window.clearTimeout(this.autoplayTimer);
          if (ctx.state === "suspended") this.fail("clickToEnableAudio", true);
        };
        void ctx.resume().then(() => {
          if (attempt !== this.resumeAttempt) return;
          window.clearTimeout(this.autoplayTimer);
          if (ctx.state === "running") this.onGestureWait?.(false);
        }, blocked);
        // An activated context may need time to cold-start the audio device.
        if (navigator.userActivation?.hasBeenActive === false) {
          this.autoplayTimer = window.setTimeout(() => {
            if (attempt === this.resumeAttempt && ctx.state === "suspended" &&
                navigator.userActivation?.hasBeenActive === false) this.onGestureWait?.(true);
          }, 3000);
        }
      }
      return true;
    } catch {
      this.fail("couldNotOpenAudioOutput");
      return false;
    }
  }

  private fail(message: MessageKey, autoplayBlocked = false): void {
    if (!this.enabled || this.closed) return;
    this.setEnabled(false);
    this.onBlocked?.(message, autoplayBlocked);
  }

  decodeFrame(opusBytes: Uint8Array): void {
    if (!this.enabled || opusBytes.length === 0) return;
    if (!this.audioCtx && !this.unlock()) return;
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
            this.fail("unsupportedAudioFormat");
          } finally {
            data.close();
          }
        },
        error: () => {
          if (decoder === this.audioDecoder) this.fail("audioDecodingFailed");
        },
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
          timestamp: Math.round(performance.now() * 1000),
          data: opusBytes,
        }),
      );
    } catch {
      this.fail("audioDecodingFailed");
    }
  }

  release(): void {
    this.resumeAttempt++;
    window.clearTimeout(this.autoplayTimer);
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

  dispose(): void {
    this.closed = true;
    this.release();
  }
}
