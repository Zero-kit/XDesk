import { sha256 } from "@noble/hashes/sha2";
import { bytesToHex } from "@noble/hashes/utils";
import { tr } from "../i18n/index.ts";
import type { TransferPacket } from "./fileProtocol";
import { hashDownload, workerHash } from "./downloadHash.ts";
import { DownloadStore, type DownloadData } from "./downloadStore.ts";
import { FILE_CHUNK_BYTES as CHUNK, LOCAL_FILE_BLOCK_BYTES, MAX_TRANSFER_FILE_MB } from "./product.ts";
import { encodeFileChunk, FILE_UPLOAD, MAX_TRANSFER_FILE_BYTES } from "./fileProtocol.ts";

export type UploadFile = Pick<File, "name" | "size"> & {
  slice(start: number, end: number): { arrayBuffer(): Promise<ArrayBuffer> };
};
type SaveDownload = (data: DownloadData, signal: AbortSignal) => Promise<void>;
type Source = { release?: () => void } & ({ file: UploadFile; dir?: string } | { path: string; name: string; save?: SaveDownload });
type PartialDownload = { source: Source; digest: string; download: DownloadStore; prefix: number; expires: number };
export type Task = {
  id: string;
  source: Source;
  name: string;
  total: number;
  bytes: number;
  hashed?: number;
  speed: number;
  state: "queued" | "transferring" | "confirming" | "completed" | "failed" | "cancelled";
  error?: string;
};
const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const MiB = 1024 ** 2;
const transferIdleMs = 90_000;
const partialLifetimeMs = 5 * 60_000;
export const FILE_READ_BYTES = LOCAL_FILE_BLOCK_BYTES;

async function uploadChecksum(file: UploadFile, signal: AbortSignal, progress: (bytes: number) => void) {
  const size = file.size;
  // Browser File objects can be cloned to the worker. Native file handles
  // must stay in their authorized window and use the bounded slice reader.
  if (size >= MiB && file instanceof Blob && typeof Worker !== "undefined") {
    try {
      return await workerHash(file, signal, progress);
    } catch {
      signal.throwIfAborted();
      progress(0);
    }
  }
  const hash = sha256.create();
  for (let pos = 0; pos < size; pos += FILE_READ_BYTES) {
    signal.throwIfAborted();
    const end = Math.min(size, pos + FILE_READ_BYTES);
    const data = new Uint8Array(await file.slice(pos, end).arrayBuffer());
    signal.throwIfAborted();
    if (data.length !== end - pos) throw new Error("File length changed while reading");
    hash.update(data);
    progress(end);
  }
  return bytesToHex(hash.digest());
}

export class Transfers {
  tasks: Task[] = [];
  limit = 0;
  private autoLimit = 0;
  private get rate() {
    return this.autoLimit && this.limit ? Math.min(this.autoLimit, this.limit) : this.autoLimit || this.limit;
  }
  setRate(value: number, automatic = false) {
    const before = this.rate;
    if (automatic) this.autoLimit = value;
    else this.limit = value;
    const t = this.current;
    if (before !== this.rate && t && "path" in t.source) {
      this.send(
        JSON.stringify({
          type: "fs.get.rate",
          id: t.id,
          rate: this.rate * MiB,
        }),
      );
    }
    if (!automatic) this.changed();
  }
  clearFinished() {
    this.cachePartial();
    this.tasks.filter(t => this.finished(t)).forEach(t => this.release(t));
    this.tasks = this.tasks.filter((t) => !this.finished(t));
    this.changed();
  }
  send!: (packet: string | Uint8Array) => boolean;
  buffered = () => 0;
  refresh = (_dir?: string) => {};
  changed = () => {};
  private current?: Task;
  private checksumOrSave?: AbortController;
  private download?: DownloadStore;
  private count = 0;
  private probe?: (offset: number) => void;
  private digest?: string;
  private resumed = 0;
  // Retain only the latest interrupted download. Reuse requires the same
  // task source, contiguous chunks and the same host checksum.
  private partial?: PartialDownload;
  private partialTimer?: ReturnType<typeof setTimeout>;
  private resumeCandidate?: PartialDownload;

  private cachePartial(partial?: PartialDownload) {
    clearTimeout(this.partialTimer);
    if (this.partial !== partial) this.partial?.download.dispose();
    this.partial = undefined;
    if (!partial) return;
    if (partial.expires <= Date.now()) return partial.download.dispose();
    this.partial = partial;
    this.partialTimer = setTimeout(() => this.cachePartial(), partial.expires - Date.now());
  }

  private rememberDownload() {
    if (!this.current || !("path" in this.current.source)) return;
    if (!this.digest) {
      const candidate = this.resumeCandidate;
      this.resumeCandidate = undefined;
      if (candidate) this.cachePartial(candidate);
      return;
    }
    const download = this.download;
    if (!download || download.count === this.count) return;
    const prefix = download.retainPrefix();
    if (prefix) {
      this.download = undefined;
      this.cachePartial({ source: this.current.source, digest: this.digest, download, prefix, expires: Date.now() + partialLifetimeMs });
    }
  }

  private releaseDownload() {
    this.resumeCandidate?.download.dispose();
    this.resumeCandidate = undefined;
    this.download?.dispose();
    this.download = undefined;
  }
  private started = 0;
  private last = 0;
  private timer?: ReturnType<typeof setTimeout>;

  add(sources: Source[]) {
    for (const source of sources) {
      const file = "file" in source ? source.file : null;
      this.tasks.push({
        id: Math.random().toString(36).slice(2) + Date.now().toString(36),
        source,
        name: "file" in source ? source.file.name : source.name,
        state: "queued",
        total: file?.size ?? 0,
        bytes: 0,
        speed: 0,
      });
    }
    this.changed();
    this.next();
  }
  reset() {
    this.rememberDownload();
    clearTimeout(this.timer);
    this.probe?.(0);
    this.checksumOrSave?.abort();
    this.checksumOrSave = undefined;
    this.releaseDownload();
    this.current = undefined;
    for (const t of this.tasks)
      if (!this.finished(t)) {
        t.state = "failed";
        t.error = tr("connectionLost");
      }
    this.changed();
  }
  dispose() {
    this.reset();
    this.cachePartial();
    this.tasks.forEach(t => this.release(t));
    this.tasks = [];
  }
  private release(t: Task) {
    t.source.release?.();
    t.source.release = undefined;
  }
  finished(t: Task) {
    return ["failed", "cancelled", "completed"].includes(t.state);
  }
  retry(t: Task) {
    if (t.state !== "failed" && t.state !== "cancelled") return;
    this.tasks = this.tasks.filter((other) => other !== t);
    this.add([t.source]);
  }
  remove(t: Task) {
    if (!this.finished(t)) return;
    if (this.partial?.source === t.source) this.cachePartial();
    this.release(t);
    this.tasks = this.tasks.filter((other) => other !== t);
    this.changed();
  }
  cancel(t: Task) {
    if (t === this.current) this.finish(t, "cancelled");
    else if (t.state === "queued") {
      t.state = "cancelled";
      this.changed();
    }
  }
  private finish(t: Task, state: Task["state"], error?: string) {
    if (this.current !== t) return;
    if (state === "failed") this.rememberDownload();
    else if (this.partial?.source === t.source) this.cachePartial();
    this.probe?.(0);
    this.checksumOrSave?.abort();
    this.checksumOrSave = undefined;
    this.current = undefined;
    clearTimeout(this.timer);
    this.releaseDownload();
    t.state = state;
    t.error = error;
    if (state !== "completed") {
      try {
        this.send(JSON.stringify({
          type: "file" in t.source ? "file.cancel" : "fs.get.cancel",
          id: t.id,
        }));
      } catch {
        // A disconnected channel may reject cancellation. Finish the local task.
      }
    } else {
      this.release(t);
      if ("file" in t.source) this.refresh(t.source.dir);
    }
    this.changed();
    queueMicrotask(() => this.next());
  }
  private progress(t: Task, n: number) {
    const now = performance.now();
    t.bytes += n;
    if (now - this.last < 120 && t.bytes !== t.total && n) return;
    this.last = now;
    this.armTimeout(t);
    t.speed = ((t.bytes - this.resumed) * 1000) / Math.max(now - this.started, 1);
    this.changed();
  }
  private armTimeout(t: Task, message: "transferTimedOut" | "uploadReadFailed" = "transferTimedOut") {
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.finish(t, "failed", tr(message)), transferIdleMs);
  }
  private next() {
    if (this.current) return;
    const t = this.tasks.find((t) => t.state === "queued");
    if (!t) return;
    this.current = t;
    if (this.partial?.source === t.source) {
      if (this.partial.expires > Date.now()) {
        this.resumeCandidate = this.partial;
        this.partial = undefined;
      }
      this.cachePartial();
    }
    this.started = performance.now();
    this.count = 0;
    this.resumed = 0;
    this.digest = undefined;
    t.state = "transferring";
    this.progress(t, 0);
    if ("file" in t.source) {
      void this.upload(t, t.source.file, t.source.dir).catch(() => this.finish(t, "failed", tr("uploadReadFailed")));
    } else if (
      !this.send(
        JSON.stringify({
          type: "fs.get",
          id: t.id,
          path: t.source.path,
          offset: (this.resumeCandidate?.prefix ?? 0) * CHUNK,
          rate: this.rate * MiB,
        }),
      )
    ) {
      this.finish(t, "failed", tr("connectionInterrupted"));
    }
  }
  private sendUploadPacket(t: Task, packet: object): boolean {
    try {
      if (this.send(packet instanceof Uint8Array ? packet : JSON.stringify(packet))) return true;
    } catch {
      // RTCDataChannel.send can throw even when the channel appeared open.
    }
    this.finish(t, "failed", tr(t.bytes ? "uploadSendInterrupted" : "uploadSendFailed"));
    return false;
  }

  private async upload(t: Task, file: UploadFile, dir?: string) {
    const size = file.size;
    if (!size || size > MAX_TRANSFER_FILE_BYTES) return this.finish(t, "failed", tr("invalidFileSize", MAX_TRANSFER_FILE_MB));
    const controller = new AbortController();
    this.checksumOrSave = controller;
    t.hashed = 0;
    this.armTimeout(t, "uploadReadFailed");
    this.changed();
    const progress = (end: number) => {
      if (controller.signal.aborted || this.current !== t) return;
      this.armTimeout(t, "uploadReadFailed");
      t.hashed = end;
      if (performance.now() - this.last >= 100) {
        this.last = performance.now();
        this.changed();
      }
    };
    const checksum = await uploadChecksum(file, controller.signal, progress);
    if (this.current !== t || controller.signal.aborted) return;
    this.checksumOrSave = undefined;
    t.hashed = undefined;
    this.started = performance.now();
    this.progress(t, 0);
    const meta = { id: t.id, name: file.name, size, dir, sha256: checksum };
    let offset = 0;
    if (size > CHUNK) {
      offset = await new Promise<number>((resolve) => {
        const timer = setTimeout(() => done(0), 2000);
        const done = (value: number) => {
          clearTimeout(timer);
          this.probe = undefined;
          resolve(value > 0 && value < size && value % CHUNK === 0 ? value : 0);
        };
        this.probe = done;
        if (!this.sendUploadPacket(t, { type: "file.probe", ...meta })) done(0);
      });
      if (this.current !== t) return;
    }
    const chunks = Math.ceil((size - offset) / CHUNK);
    t.bytes = this.resumed = offset;
    if (!this.sendUploadPacket(t, { type: "file.start", ...meta, chunks, offset })) return;
    let nextSend = 0;
    for (let index = 0; index < chunks; index++) {
      if (this.current !== t) return;
      const start = offset + index * CHUNK;
      const end = Math.min(start + CHUNK, size);
      const data = new Uint8Array(await file.slice(start, end).arrayBuffer());
      if (data.length !== end - start) throw new Error("File length changed while reading");
      // Charge read, transport and backpressure time against the pacing interval.
      // A stalled transfer may send one chunk immediately, never a catch-up burst.
      const wait = nextSend - performance.now();
      if (this.rate && wait > 0) await sleep(wait);
      while (this.current === t && this.buffered() > 128 * 1024) await sleep(15);
      if (this.current !== t) return;
      nextSend = this.rate ? performance.now() + (data.length * 1000) / (this.rate * MiB) : 0;
      if (!this.sendUploadPacket(t, encodeFileChunk(FILE_UPLOAD, t.id, index, data))) return;
      if (index + 1 === chunks) t.state = "confirming";
      this.progress(t, data.length);
      if (!this.rate && (index + 1) % 4 === 0 && index + 1 < chunks) await sleep(2);
    }
  }
  receive(pkt: TransferPacket) {
    const t = this.current;
    if (!t || this.checksumOrSave || t.id !== pkt.id) return;
    if ("file" in t.source) {
      if (pkt.type === "file.probe.res") this.probe?.(pkt.offset ?? 0);
      if (pkt.type === "file.ack") this.finish(t, pkt.ok ? "completed" : "failed", pkt.error);
      return;
    }
    if (pkt.type === "fs.file.ack" && !pkt.ok) return this.finish(t, "failed", pkt.error);
    try {
      if (pkt.type === "fs.file.start") {
        if (this.download || !pkt.sha256 || !/^[0-9a-f]{64}$/.test(pkt.sha256)) throw Error();
        const saved = this.resumeCandidate;
        this.resumeCandidate = undefined;
        const offset = pkt.offset ?? 0;
        const size = pkt.size ?? -1;
        const count = (pkt.chunks ?? -1) + offset / CHUNK;
        if (!Number.isSafeInteger(size) || size < 0 || size > MAX_TRANSFER_FILE_BYTES || count !== Math.ceil(size / CHUNK)) {
          saved?.download.dispose();
          throw Error();
        }
        if (offset) {
          if (
            !saved ||
            offset !== saved.prefix * CHUNK ||
            saved.digest !== pkt.sha256 ||
            offset >= size
          ) {
            saved?.download.dispose();
            throw Error();
          }
          this.download = saved.download;
          t.bytes = this.resumed = offset;
        } else {
          saved?.download.dispose();
          this.download = new DownloadStore(size);
        }
        this.digest = pkt.sha256;
        this.count = count;
        t.total = size;
        if (!t.source.save) t.name = pkt.name || t.name;
        this.progress(t, 0);
      } else if (pkt.type === "fs.file.chunk" && pkt.index != null && pkt.bytes instanceof Uint8Array) {
        const i = pkt.index + this.resumed / CHUNK;
        if (!this.download || !Number.isInteger(pkt.index) || pkt.index < 0) throw Error();
        if (this.download.has(i)) return;
        const data = pkt.bytes;
        if (i < 0 || i >= this.count || data.length !== Math.min(CHUNK, t.total - i * CHUNK)) throw Error();
        this.download.add(i, data);
        this.progress(t, data.length);
      } else return;
      if (this.current !== t || this.download.count !== this.count) return;
      this.verifyDownload(t, this.download, t.source.save);
    } catch {
      this.finish(t, "failed", tr("invalidFileData"));
    }
  }

  private verifyDownload(t: Task, download: DownloadStore, save?: SaveDownload) {
    const controller = new AbortController();
    this.checksumOrSave = controller;
    const { signal } = controller;
    const fail = () => this.finish(t, "failed", tr("invalidFileData"));
    const verified = (data: DownloadData, digest: string) => {
      if (signal.aborted || this.current !== t) return;
      if (digest !== this.digest) return fail();
      if (save) {
        t.state = "confirming";
        this.progress(t, 0);
        if (!signal.aborted) void save(data, signal).then(
          () => this.finish(t, "completed"),
          () => this.finish(t, "failed", tr("saveFailed")),
        );
        return;
      }
      const retained = data instanceof Blob;
      const blob = retained ? data : new Blob(Array.from(data) as BlobPart[]);
      const link = document.createElement("a");
      const url = URL.createObjectURL(blob);
      setTimeout(() => {
        URL.revokeObjectURL(url);
        if (retained) download.dispose();
      }, 60_000);
      link.href = url;
      link.download = t.name;
      link.click();
      if (retained) this.download = undefined;
      this.finish(t, "completed");
    };
    const check = (data: DownloadData) => {
      signal.throwIfAborted();
      const digest = hashDownload(data, signal, () => this.armTimeout(t));
      if (typeof digest === "string") verified(data, digest);
      else void digest.then(value => verified(data, value)).catch(fail);
    };
    const data = download.finish(this.count, t.total);
    if (data instanceof Promise) void data.then(check).catch(fail);
    else check(data);
  }
}
