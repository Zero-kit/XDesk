import { MAX_TRANSFER_FILE_MB } from "./product.ts";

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
  data?: string;
}

export interface FilePacket extends TransferPacket {
  path?: string;
  parent?: string;
  entries?: FileEntry[];
}
