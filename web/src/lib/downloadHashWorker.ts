import { sha256 } from "@noble/hashes/sha2";
import { bytesToHex } from "@noble/hashes/utils";

import { LOCAL_FILE_BLOCK_BYTES } from "./product.ts";

const hash = sha256.create();
self.onmessage = async ({ data }: MessageEvent<Uint8Array[] | Blob | null>) => {
  if (data === null) {
    self.postMessage(bytesToHex(hash.digest()));
    return;
  }
  if (data instanceof Blob) {
    const block = LOCAL_FILE_BLOCK_BYTES;
    try {
      for (let offset = 0; offset < data.size; offset += block) {
        const end = Math.min(offset + block, data.size);
        const bytes = new Uint8Array(await data.slice(offset, end).arrayBuffer());
        if (bytes.length !== end - offset) throw new Error("File changed while reading");
        hash.update(bytes);
        self.postMessage(end);
      }
      self.postMessage(bytesToHex(hash.digest()));
    } catch {
      self.postMessage(false);
    }
    return;
  }
  for (const chunk of data) hash.update(chunk);
  self.postMessage(null);
};
