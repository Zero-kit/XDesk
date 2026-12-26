export const MIC_CAPTURE_CODE = `
// The AudioContext resamples at 16 kHz. Only a confirmed microphone
// session connects a source. The output is intentionally silent.
class XDeskMicCapture extends AudioWorkletProcessor {
  constructor({ processorOptions }) {
    super();
    this.mic = processorOptions.mic;
    this.offset = 0;
  }

  process(inputs) {
    const mono = inputs[0]?.[0];
    if (!mono) return true;
    for (let i = 0; i < mono.length; ++i) {
      if (!this.offset) {
        this.packet = new DataView(new ArrayBuffer(645));
        this.packet.setUint8(0, 5);
        this.packet.setUint32(1, this.mic);
      }
      const value = Math.min(1, Math.max(-1, mono[i]));
      this.packet.setInt16(5 + 2 * this.offset, Math.round(value * (value < 0 ? 32768 : 32767)), true);
      if (++this.offset === 320) {
        const frame = this.packet.buffer;
        this.port.postMessage({ frame, time: currentTime }, [frame]);
        this.offset = 0;
      }
    }
    return true;
  }
}

registerProcessor("xdesk-mic-capture", XDeskMicCapture);
`;
