// Main profile, SDR 8-bit 4:2:0. Annex A of the AV1 specification limits
// picture size, display samples/sec and bitrate independently for each level.
// Use the lowest sufficient Main tier for the capability query only.
const levels = [
  // index, width, height, picture samples, display rate, Main tier Mbps
  [0, 2048, 1152, 147456, 4423680, 1.5],
  [1, 2816, 1584, 278784, 8363520, 3],
  [4, 4352, 2448, 665856, 19975680, 6],
  [5, 5504, 3096, 1065024, 31950720, 10],
  [8, 6144, 3456, 2359296, 70778880, 12],
  [9, 6144, 3456, 2359296, 141557760, 20],
  [12, 8192, 4352, 8912896, 267386880, 30],
  [13, 8192, 4352, 8912896, 534773760, 40],
  [14, 8192, 4352, 8912896, 1069547520, 60],
  [16, 16384, 8704, 35651584, 1069547520, 60],
  [17, 16384, 8704, 35651584, 2139095040, 100],
  [18, 16384, 8704, 35651584, 4278190080, 160],
];

function codecName(index: number, high = false) {
  return `av01.0.${String(index).padStart(2, "0")}${high ? "H" : "M"}.08`;
}

export type DecodeTarget = Pick<VideoConfiguration, "width" | "height" | "framerate" | "bitrate">;

export function av1ProbeCodec({ width, height, framerate, bitrate }: DecodeTarget) {
  const samples = width * height;
  const level = levels.find(([, w, h, size, rate, mbps]) =>
    width <= w && height <= h && samples <= size && samples * framerate <= rate && bitrate <= mbps * 1e6);
  return level && codecName(level[0]);
}

// Read the first operating point directly from the low-overhead sequence
// header (AV1 5.5.1). The encoder can choose a different tier or level from
// the estimate, including after a change in resolution or bitrate.
function sequenceCodec(data: Uint8Array): string | undefined {
  let pos = 0;
  const read = (n: number) => {
    let result = 0;
    for (let i = 0; i < n; i++, pos++) result = result * 2 + ((data[pos >> 3] >> (7 - (pos & 7))) & 1);
    return result;
  };
  if (read(5) !== 0) return; // Main profile, moving video
  if (read(1)) {
    pos += 64;
    if (read(1)) {
      let zeros = 0;
      while (!read(1)) if (++zeros >= 32) return;
      pos += zeros;
    }
    if (read(1)) pos += 47;
  }
  pos += 1 + 5 + 12; // initial_display_delay_present, operating_points_cnt_minus_1, operating_point_idc
  const index = read(5);
  const high = index > 7 && read(1) === 1;
  if (pos > data.length * 8 || index > 19 || (index < 12 && (index & 3) > 1)) return;
  return codecName(index, high);
}

export function av1FrameCodec(data: Uint8Array): string | undefined {
  let offset = 0;
  for (let obu = 0; offset < data.length && obu < 32; obu++) {
    const header = data[offset++];
    if ((header & 0x83) !== 2) return; // require an OBU size, reject forbidden/reserved bits
    if (header & 4) offset++;
    const type = header >> 3;
    if (type === 3 || type === 6) return;
    let size = 0;
    for (let scale = 1; ; scale *= 128) {
      if (offset >= data.length || scale > 2 ** 28) return;
      const byte = data[offset++];
      size += (byte & 127) * scale;
      if (!(byte & 128)) break;
    }
    if (offset + size > data.length) return;
    if (type === 1) return sequenceCodec(data.subarray(offset, offset + size));
    offset += size;
  }
}
