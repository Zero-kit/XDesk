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
