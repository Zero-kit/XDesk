// Compact binary real-time input frame encoders matching server/internal/stream/protocol.go.

const mouseBuf = new Uint8Array(5);
const mouseView = new DataView(mouseBuf.buffer);

const gamepadBuf = new Uint8Array(14);
const gamepadView = new DataView(gamepadBuf.buffer);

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

export function encodeMouseAbs(nx: number, ny: number): Uint8Array {
  const cx = Math.min(1, Math.max(0, nx));
  const cy = Math.min(1, Math.max(0, ny));
  mouseBuf[0] = 0x11;
  mouseView.setUint16(1, Math.round(cx * 65535), false);
  mouseView.setUint16(3, Math.round(cy * 65535), false);
  return mouseBuf;
}

export function encodeMouseWheel(dx: number, dy: number): Uint8Array {
  mouseBuf[0] = 0x12;
  mouseView.setInt16(1, clampI16(dx), false);
  mouseView.setInt16(3, clampI16(dy), false);
  return mouseBuf;
}

export function encodeGamepad(
  index: number,
  buttons: number,
  lt: number,
  rt: number,
  lx: number,
  ly: number,
  rx: number,
  ry: number,
): Uint8Array {
  gamepadBuf[0] = 0x13;
  gamepadBuf[1] = index & 0xff;
  gamepadView.setUint16(2, buttons & 0xffff, false);
  gamepadBuf[4] = lt & 0xff;
  gamepadBuf[5] = rt & 0xff;
  gamepadView.setInt16(6, clampI16(lx), false);
  gamepadView.setInt16(8, clampI16(ly), false);
  gamepadView.setInt16(10, clampI16(rx), false);
  gamepadView.setInt16(12, clampI16(ry), false);
  return gamepadBuf;
}
