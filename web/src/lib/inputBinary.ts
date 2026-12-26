// Compact binary real-time input frame encoders matching server/internal/stream/protocol.go.

const mouseBuf = new Uint8Array(5);
const mouseView = new DataView(mouseBuf.buffer);

function clampI16(v: number): number {
  const r = Math.round(v);
  if (r > 32767) return 32767;
  if (r < -32768) return -32768;
  return r;
}

export function encodeMouseRel(dx: number, dy: number): Uint8Array {
  mouseBuf[0] = 0x10;
  mouseView.setInt16(1, clampI16(dx), false);
  mouseView.setInt16(3, clampI16(dy), false);
  return mouseBuf;
}

// Mouse and touch share one sequence across the unordered motion and
// reliable button channels. The transport consumes each buffer synchronously.
export class AbsolutePointer {
  private sequence = 0;
  private packet = new Uint8Array(9);
  private view = new DataView(this.packet.buffer);

  private advance() {
    this.sequence = ((this.sequence + 1) >>> 0) || 1;
    return this.sequence;
  }

  move(nx: number, ny: number) {
    this.packet[0] = 0x11;
    this.view.setUint16(1, Math.round(Math.min(1, Math.max(0, nx)) * 65535));
    this.view.setUint16(3, Math.round(Math.min(1, Math.max(0, ny)) * 65535));
    this.view.setUint32(5, this.advance());
    return this.packet;
  }

  button(btn: number, dn: boolean, x: number, y: number) {
    return JSON.stringify({ type: "mb", btn, dn, has_xy: true, x, y, pointer_seq: this.advance() });
  }
}

// One typical wheel notch is 100 CSS pixels or three lines. Trackpads
// produce fractional CSS pixels, and page deltas represent a whole viewport.
export class WheelAccumulator {
  private x = 0;
  private y = 0;

  clear() {
    this.x = this.y = 0;
  }

  take(mode: number, dx: number, dy: number): Uint8Array | null {
    if (!Number.isFinite(dx) || !Number.isFinite(dy)) return null;
    const scale = mode === 1 ? 40 : mode === 2 ? 960 : 1.2;
    this.x += Math.max(-1440, Math.min(1440, dx * scale));
    this.y -= Math.max(-1440, Math.min(1440, dy * scale));
    const x = Math.round(this.x);
    const y = Math.round(this.y);
    if (!x && !y) return null;
    this.x -= x;
    this.y -= y;
    return encodeMouseWheel(x, y);
  }
}

export function encodeMouseWheel(dx: number, dy: number): Uint8Array {
  mouseBuf[0] = 0x12;
  mouseView.setInt16(1, clampI16(dx), false);
  mouseView.setInt16(3, clampI16(dy), false);
  return mouseBuf;
}

export type GamepadSample = readonly [
  index: number,
  buttons: number,
  lt: number,
  rt: number,
  lx: number,
  ly: number,
  rx: number,
  ry: number,
];

export function encodeGamepad([index, buttons, lt, rt, lx, ly, rx, ry]: GamepadSample, sequence: number): Uint8Array {
  const gamepadBuf = new Uint8Array(18);
  const gamepadView = new DataView(gamepadBuf.buffer);
  gamepadBuf[0] = 0x13;
  gamepadBuf[1] = index & 0xff;
  gamepadView.setUint16(2, buttons & 0xffff, false);
  gamepadBuf[4] = lt & 0xff;
  gamepadBuf[5] = rt & 0xff;
  gamepadView.setInt16(6, clampI16(lx), false);
  gamepadView.setInt16(8, clampI16(ly), false);
  gamepadView.setInt16(10, clampI16(rx), false);
  gamepadView.setInt16(12, clampI16(ry), false);
  gamepadView.setUint32(14, sequence);
  return gamepadBuf;
}
