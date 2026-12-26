export function extractAvcCodecFromAnnexB(data: Uint8Array): string {
  const len = data.length;
  for (let i = 0; i + 4 < len; i++) {
    let scLen = 0;
    if (data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 1) {
      scLen = 3;
    } else if (i + 5 < len && data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 0 && data[i + 3] === 1) {
      scLen = 4;
    }
    if (scLen > 0) {
      const start = i + scLen;
      if (start + 3 < len && (data[start] & 0x1f) === 7) {
        const p = data[start + 1].toString(16).padStart(2, "0");
        const c = data[start + 2].toString(16).padStart(2, "0");
        const l = data[start + 3].toString(16).padStart(2, "0");
        return `avc1.${p}${c}${l}`;
      }
    }
  }
  return "avc1.42e01f";
}

function stripEmulationPrevention(bytes: Uint8Array, start: number, maxLen: number): number[] {
  const out: number[] = [];
  let zeros = 0;
  for (let i = start; i < bytes.length && out.length < maxLen; i++) {
    const b = bytes[i];
    if (zeros >= 2 && b === 3) {
      zeros = 0;
      continue;
    }
    out.push(b);
    zeros = b === 0 ? zeros + 1 : 0;
  }
  return out;
}

function reverseBits32(v: number): number {
  let x = v >>> 0;
  let r = 0;
  for (let i = 0; i < 32; i++) {
    r = (r << 1) | (x & 1);
    x >>>= 1;
  }
  return r >>> 0;
}

export function extractHevcCodecFromAnnexB(data: Uint8Array): string {
  const len = data.length;
  for (let i = 0; i + 4 < len; i++) {
    let scLen = 0;
    if (data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 1) {
      scLen = 3;
    } else if (i + 5 < len && data[i] === 0 && data[i + 1] === 0 && data[i + 2] === 0 && data[i + 3] === 1) {
      scLen = 4;
    }
    if (scLen > 0) {
      const start = i + scLen;
      if (start + 2 < len) {
        const nalType = (data[start] >> 1) & 0x3f;
        if (nalType === 33) {
          const rbsp = stripEmulationPrevention(data, start + 3, 12);
          if (rbsp.length >= 12) {
            const profileSpace = (rbsp[0] >> 6) & 0x03;
            const tierFlag = (rbsp[0] >> 5) & 0x01;
            const profileIdc = rbsp[0] & 0x1f;
            const compat = ((rbsp[1] << 24) | (rbsp[2] << 16) | (rbsp[3] << 8) | rbsp[4]) >>> 0;
            const compatHex = reverseBits32(compat).toString(16);
            const levelIdc = rbsp[11];
            const spaceStr = ["", "A", "B", "C"][profileSpace] || "";
            const tierStr = tierFlag ? "H" : "L";
            return `hvc1.${spaceStr}${profileIdc}.${compatHex}.${tierStr}${levelIdc}.B0`;
          }
        }
      }
    }
  }
  return "hvc1.1.6.L120.B0";
}

// A large decode backlog costs extra latency even after the transport
// has recovered. Only discard it when a new reference chain is required.
export const WS_DECODE_BACKLOG = 8;
export const WS_KEY_RETRY_MS = 1000;
