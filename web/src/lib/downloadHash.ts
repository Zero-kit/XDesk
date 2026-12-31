import { sha256 } from "@noble/hashes/sha2";
import { bytesToHex } from "@noble/hashes/utils";
import { downloadChunks, type DownloadData } from "./downloadStore.ts";

// File chunks are 32 KiB. Keep the structured-clone work and the worker's
// input queue bounded to about 1 MiB, while retaining the chunks for saving.
const batchChunks = 32;

export function workerHash(chunks: DownloadData, signal: AbortSignal, progress: (bytes: number) => void) {
  return new Promise<string>((resolve, reject) => {
    const worker = new Worker(new URL("./downloadHashWorker.ts", import.meta.url), { type: "module" });
    let offset = 0;

    function cleanup() {
      signal.removeEventListener("abort", abort);
      worker.terminate();
    }
    function fail(error: unknown) {
      cleanup();
      reject(error);
    }
    function abort() {
      fail(signal.reason);
    }
    function send() {
      try {
        if (chunks instanceof Blob) {
          worker.postMessage(chunks);
          return;
        }
        const end = Math.min(offset + batchChunks, chunks.length);
        worker.postMessage(offset === end ? null : chunks.slice(offset, end));
        offset = end;
      } catch (error) {
        fail(error);
      }
    }

    signal.addEventListener("abort", abort, { once: true });
    worker.onmessage = ({ data }: MessageEvent<unknown>) => {
      if (signal.aborted) return;
      if (data === null && !(chunks instanceof Blob)) {
        progress(0);
        send();
      } else if (typeof data === "number" && chunks instanceof Blob && data > offset && data <= chunks.size) {
        offset = data;
        progress(data);
      } else if (typeof data === "string" && /^[0-9a-f]{64}$/.test(data)) {
        cleanup();
        resolve(data);
      } else fail(new Error("Invalid checksum response"));
    };
    worker.onerror = event => {
      event.preventDefault();
      fail(new Error("Checksum worker failed"));
    };
    worker.onmessageerror = () => fail(new Error("Checksum worker response failed"));
    if (signal.aborted) abort();
    else send();
  });
}

async function hashInBatches(chunks: DownloadData, signal: AbortSignal, progress: () => void) {
  signal.throwIfAborted();
  const hash = sha256.create();
  if (chunks instanceof Blob) {
    for await (const chunk of downloadChunks(chunks, signal)) {
      hash.update(chunk);
      progress();
    }
    return bytesToHex(hash.digest());
  }
  for (let i = 0; i < chunks.length; i += batchChunks) {
    // This also covers WebViews that expose Worker but cannot launch the module.
    await new Promise<void>(resolve => setTimeout(resolve, 0));
    signal.throwIfAborted();
    for (const chunk of chunks.slice(i, i + batchChunks)) hash.update(chunk);
    progress();
  }
  return bytesToHex(hash.digest());
}

export function hashDownload(chunks: DownloadData, signal: AbortSignal, progress: () => void) {
  signal.throwIfAborted();
  if (!(chunks instanceof Blob) && chunks.length <= batchChunks) {
    const hash = sha256.create();
    for (const chunk of chunks) hash.update(chunk);
    return bytesToHex(hash.digest());
  }
  if (typeof Worker === "undefined") return hashInBatches(chunks, signal, progress);
  return workerHash(chunks, signal, progress).catch(() => hashInBatches(chunks, signal, progress));
}
