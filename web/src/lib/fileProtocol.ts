import { FILE_CHUNK_BYTES, MAX_TRANSFER_FILE_MB } from "./product.ts";

export const MAX_TRANSFER_FILE_BYTES = MAX_TRANSFER_FILE_MB * 1024 * 1024;

export interface FileEntry {
  name: string;
  path: string;
  is_dir: boolean;
  size: number;
}

export interface TransferPacket {
  type: string;
  id?: string;
  ok?: boolean;
  error?: string;
  name?: string;
  size?: number;
  chunks?: number;
  offset?: number;
  sha256?: string;
  index?: number;
  bytes?: Uint8Array;
}

export interface FilePacket extends TransferPacket {
  path?: string;
  parent?: string;
  entries?: FileEntry[];
}

export const FILE_UPLOAD = 0x01;
export const FILE_DOWNLOAD = 0x02;
const maxChunks = MAX_TRANSFER_FILE_BYTES / FILE_CHUNK_BYTES;
const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });

// See server/internal/stream/file_control.go. The index starts at zero after a resume.
export function encodeFileChunk(kind: typeof FILE_UPLOAD | typeof FILE_DOWNLOAD, id: string, index: number, bytes: Uint8Array) {
  const key = encoder.encode(id);
  if (!key.length || key.length > 255 || !Number.isInteger(index) || index < 0 || index >= maxChunks ||
      !bytes.length || bytes.length > FILE_CHUNK_BYTES) throw new RangeError("Invalid file chunk");
  const frame = new Uint8Array(6 + key.length + bytes.length);
  frame[0] = kind;
  frame[1] = key.length;
  frame.set(key, 2);
  new DataView(frame.buffer).setUint32(2 + key.length, index);
  frame.set(bytes, 6 + key.length);
  return frame;
}

export function decodeFileChunk(frame: Uint8Array) {
  const kind = frame[0];
  if ((kind !== FILE_DOWNLOAD && kind !== FILE_UPLOAD) || !frame[1]) return;
  const header = 6 + frame[1];
  if (frame.length <= header || frame.length - header > FILE_CHUNK_BYTES) return;
  const index = new DataView(frame.buffer, frame.byteOffset, frame.byteLength).getUint32(header - 4);
  if (index >= maxChunks) return;
  try {
    const id = decoder.decode(frame.subarray(2, header - 4));
    return { type: kind === FILE_DOWNLOAD ? "fs.file.chunk" : "file.chunk", id, index, bytes: frame.subarray(header) };
  } catch {
    return;
  }
}
