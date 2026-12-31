import { FILE_CHUNK_BYTES as CHUNK } from "./product.ts";
import type { DownloadStoreMessage } from "./downloadStoreWorker";

export type DownloadData = readonly Uint8Array[] | Blob;
const diskThreshold = 32 * 1024 ** 2;
const batchSize = 32;
const maxPending = 512;
const workerTimeout = 8000;

function diskSpoolEnabled() {
  // An abrupt tab termination can leave files behind. Keep the spool opt-in
  // until it has a crash-safe cleanup policy shared across tabs.
  return typeof location !== "undefined" && new URLSearchParams(location.search).get("xdeskDownloadSpool") === "1";
}

export async function* downloadChunks(data: DownloadData, signal: AbortSignal) {
  if (!(data instanceof Blob)) {
    yield* data;
    return;
  }
  const readSize = batchSize * CHUNK;
  for (let offset = 0; offset < data.size; offset += readSize) {
    signal.throwIfAborted();
    const block = await data.slice(offset, offset + readSize).arrayBuffer();
    signal.throwIfAborted();
    yield new Uint8Array(block);
  }
}

class DiskDownload {
  private directory: FileSystemDirectoryHandle;
  private name: string;
  private handle: FileSystemFileHandle;
  private worker: Worker;

  private constructor(directory: FileSystemDirectoryHandle, name: string, handle: FileSystemFileHandle, worker: Worker) {
    this.directory = directory;
    this.name = name;
    this.handle = handle;
    this.worker = worker;
  }

  static async open() {
    if (typeof navigator === "undefined" || !navigator.storage?.getDirectory ||
      typeof Worker === "undefined" || !globalThis.crypto?.randomUUID) return;
    const directory = await navigator.storage.getDirectory().catch(() => undefined);
    if (!directory) return;
    const name = "xdesk-download-" + crypto.randomUUID();
    let worker: Worker | undefined;
    try {
      worker = new Worker(new URL("./downloadStoreWorker.ts", import.meta.url), { type: "module" });
      const handle = await directory.getFileHandle(name, { create: true });
      const store = new DiskDownload(directory, name, handle, worker);
      await store.request({ type: "open", file: handle });
      return store;
    } catch {
      worker?.terminate();
      await directory.removeEntry(name).catch(() => {});
      return;
    }
  }

  private closed = false;
  private request(message: DownloadStoreMessage) {
    return new Promise<void>((resolve, reject) => {
      const finish = (ok: boolean) => {
        clearTimeout(timer);
        this.worker.onmessage = this.worker.onerror = this.worker.onmessageerror = null;
        if (ok) resolve();
        else reject(Error("OPFS request failed"));
      };
      const timer = setTimeout(() => finish(false), workerTimeout);
      this.worker.onmessage = event => finish(event.data === true);
      this.worker.onerror = this.worker.onmessageerror = () => finish(false);
      try {
        this.worker.postMessage(message);
      } catch {
        finish(false);
      }
    });
  }

  write(entries: [number, Uint8Array][]) {
    return this.request({ type: "write", entries: entries.map(([index, data]) => ({ at: index * CHUNK, data })) });
  }

  async close() {
    if (this.closed) return;
    this.closed = true;
    await this.request({ type: "close" }).catch(() => {});
    this.worker.terminate();
  }

  async snapshot() {
    await this.close();
    return this.handle.getFile();
  }

  async remove() {
    await this.close();
    await this.directory.removeEntry(this.name).catch(() => {});
  }
}

export class DownloadStore {
  // Null slots are complete and flushed on disk, including out-of-order chunks.
  private parts = new Map<number, Uint8Array | null>();
  private pending = new Map<number, Uint8Array>();
  private disk?: Promise<DiskDownload | undefined>;
  private writing?: Promise<void>;
  private memoryOnly = false;
  private disposed = false;

  constructor(size: number) {
    if (size >= diskThreshold && diskSpoolEnabled()) this.disk = DiskDownload.open().catch(() => undefined);
  }

  get count() { return this.parts.size; }
  has(index: number) { return this.parts.has(index); }

  add(index: number, data: Uint8Array) {
    this.parts.set(index, data);
    if (!this.disk || this.memoryOnly) return;
    if (this.pending.size >= maxPending) {
      // The sender has no per-chunk flow control for storage. Retain these
      // bytes and finish in memory if the browser cannot drain the spool.
      this.fallback();
      return;
    }
    this.pending.set(index, data);
    this.startFlush();
  }

  private startFlush() {
    if (this.writing || this.disposed || !this.pending.size) return;
    this.writing = this.flush().finally(() => {
      this.writing = undefined;
      this.startFlush();
    });
  }

  private fallback() {
    this.memoryOnly = true;
    this.pending.clear();
  }

  private async flush() {
    const disk = await this.disk;
    if (!disk) return this.fallback();
    while (this.pending.size && !this.disposed) {
      const entries = [...this.pending.entries()].slice(0, batchSize);
      for (const [index] of entries) this.pending.delete(index);
      try {
        await disk.write(entries);
      } catch {
        // Earlier, flushed batches remain readable. This batch still has
        // every payload in memory, so a partial write cannot be trusted.
        this.fallback();
        return;
      }
      for (const [index, data] of entries) if (this.parts.get(index) === data) this.parts.set(index, null);
    }
  }

  retainPrefix() {
    let count = 0;
    while (this.parts.has(count)) count++;
    for (const index of this.parts.keys()) if (index >= count) {
      this.parts.delete(index);
      this.pending.delete(index);
    }
    return count;
  }

  finish(count: number, size: number): DownloadData | Promise<DownloadData> {
    if (this.disk) return this.finishDisk(count, size);
    return Array.from({ length: count }, (_, index) => this.parts.get(index)!);
  }

  private async finishDisk(count: number, size: number): Promise<DownloadData> {
    while (this.writing) await this.writing;
    if (this.disposed) throw Error("Download cancelled");
    const disk = await this.disk;
    const parts = Array.from({ length: count }, (_, index) => {
      const part = this.parts.get(index);
      if (part === undefined) throw Error("Missing download data");
      return part;
    });
    if (!parts.includes(null)) return parts as Uint8Array[];
    const file = await disk?.snapshot();
    if (!file) throw Error("Missing OPFS file");
    if (file.size === size && parts.every(part => part === null)) return file;
    return new Blob(parts.map((part, index) => {
      if (part) return part as Uint8Array<ArrayBuffer>;
      const end = Math.min((index + 1) * CHUNK, size);
      if (end > file.size) throw Error("Missing OPFS data");
      return file.slice(index * CHUNK, end);
    }));
  }

  dispose() {
    if (this.disposed) return;
    this.disposed = true;
    this.parts.clear();
    this.pending.clear();
    const disk = this.disk;
    // Let the sole in-flight batch settle before closing the sync handle.
    if (disk) void Promise.all([disk, this.writing]).then(([opened]) => opened?.remove());
  }
}
