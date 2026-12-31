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
      // Most packets fit in a contiguous span. Keep short right channels and
      // wrapped writes on the per-sample path to avoid allocating views.
      let write = this.writeIdx;
      if (start === 0 && rr.length === n && write + n <= this.cap) {
        this.left.set(l, write);
        this.right.set(rr, write);
        write = (write + n) & this.mask;
      } else {
        for (let i = start; i < l.length; i++) {
          this.left[write] = l[i];
          this.right[write] = rr[i] ?? l[i];
          write = (write + 1) & this.mask;
        }
      }
      this.writeIdx = write;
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
    const count = Math.min(avail, outL.length);
    const read = this.readIdx;
    const mask = this.mask;
    const left = this.left;
    const right = this.right;
    for (let i = 0; i < count; i++) {
      const position = (read + i) & mask;
      outL[i] = left[position];
      if (outR) outR[i] = right[position];
    }
    this.readIdx = (read + count) & mask;
    if (count < outL.length) {
      this.primed = false;
      outL.fill(0, count);
      if (outR) outR.fill(0, count);
    }
    return true;
  }
}
registerProcessor("xdesk-pcm-processor", XDeskPcmProcessor);
