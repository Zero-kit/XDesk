import { tr } from "../i18n/index.ts";
import type { StreamControlPacket } from "./streamControl";
import { MAX_TRANSFER_FILE_BYTES } from "./streamTransfer.ts";

type Source = { file: File; dir?: string } | { path: string; name: string };
export type Task = {
  id: string;
  source: Source;
  name: string;
  total: number;
  bytes: number;
  speed: number;
  state: "queued" | "transferring" | "confirming" | "completed" | "failed" | "cancelled";
  error?: string;
};
const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const MiB = 1024 ** 2;

export class Transfers {
  tasks: Task[] = [];
  limit = 0;
  private autoLimit = 0;
  private get rate() {
    return this.autoLimit && this.limit
      ? Math.min(this.autoLimit, this.limit)
      : this.autoLimit || this.limit;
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
    this.tasks = this.tasks.filter((t) => !this.finished(t));
    this.changed();
  }
  send!: (text: string) => boolean;
  buffered = () => 0;
  refresh = (_dir?: string) => {};
  changed = () => {};
  private current?: Task;
  private parts = new Map<number, Uint8Array>();
  private count = 0;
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
    clearTimeout(this.timer);
    this.parts.clear();
    this.current = undefined;
    for (const t of this.tasks)
      if (!this.finished(t)) {
        t.state = "failed";
        t.error = tr("connectionLost");
      }
    this.changed();
  }
  finished(t: Task) {
    return ["failed", "cancelled", "completed"].includes(t.state);
  }
  remove(t: Task) {
    if (!this.finished(t)) return;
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
    this.current = undefined;
    clearTimeout(this.timer);
    this.parts.clear();
    t.state = state;
    t.error = error;
    if (state !== "completed") {
      this.send(
        JSON.stringify({
          type: "file" in t.source ? "file.cancel" : "fs.get.cancel",
          id: t.id,
        }),
      );
    } else if ("file" in t.source) this.refresh(t.source.dir);
    this.changed();
    queueMicrotask(() => this.next());
  }
  private progress(t: Task, n: number) {
    const now = performance.now();
    t.bytes += n;
    if (now - this.last < 120 && t.bytes !== t.total && n) return;
    this.last = now;
    t.speed = (t.bytes * 1000) / Math.max(now - this.started, 1);
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.finish(t, "failed", tr("transferTimedOut")), 90000);
    this.changed();
  }
  private next() {
    if (this.current) return;
    const t = this.tasks.find((t) => t.state === "queued");
    if (!t) return;
    this.current = t;
    this.started = performance.now();
    this.count = 0;
    t.state = "transferring";
    this.progress(t, 0);
    if ("file" in t.source) {
      void this.upload(t, t.source.file, t.source.dir).catch(() =>
        this.finish(t, "failed", tr("readOrSendFailed")),
      );
    } else if (
      !this.send(
        JSON.stringify({
          type: "fs.get",
          id: t.id,
          path: t.source.path,
          rate: this.rate * MiB,
        }),
      )
    ) {
      this.finish(t, "failed", tr("connectionInterrupted"));
    }
  }
  private async upload(t: Task, file: File, dir?: string) {
    const size = file.size,
      step = 32768,
      chunks = Math.ceil(size / step);
    if (!size || size > MAX_TRANSFER_FILE_BYTES)
      return this.finish(t, "failed", tr("invalidFileSize"));
    if (
      !this.send(
        JSON.stringify({
          type: "file.start",
          id: t.id,
          name: file.name,
          dir,
          size,
          chunks,
        }),
      )
    )
      throw Error();
    for (let index = 0; index < chunks; index++) {
      if (this.current !== t) return;
      const data = new Uint8Array(
        await file.slice(index * step, (index + 1) * step).arrayBuffer(),
      );
      while (this.current === t && this.buffered() > 128 * 1024)
        await sleep(15);
      if (this.current !== t) return;
      const packet = {
        type: "file.chunk",
        id: t.id,
        index,
        data: btoa(String.fromCharCode(...data)),
      };
      if (!this.send(JSON.stringify(packet))) throw Error();
      if (index + 1 === chunks) t.state = "confirming";
      this.progress(t, data.length);
      await sleep(this.rate ? (data.length * 1000) / (this.rate * MiB) : 2);
    }
  }
  receive(pkt: StreamControlPacket) {
    const t = this.current;
    if (!t || t.id !== pkt.id) return;
    if ("file" in t.source) {
      if (pkt.type === "file.ack")
        this.finish(t, pkt.ok ? "completed" : "failed", pkt.error);
      return;
    }
    if (pkt.type === "fs.file.ack" && !pkt.ok)
      return this.finish(t, "failed", pkt.error);
    try {
      if (pkt.type === "fs.file.start") {
        this.count = pkt.chunks ?? -1;
        t.total = pkt.size ?? -1;
        if (
          t.total < 0 ||
          t.total > MAX_TRANSFER_FILE_BYTES ||
          this.count !== Math.ceil(t.total / 32768)
        )
          throw Error();
        t.name = pkt.name || t.name;
        this.progress(t, 0);
      } else if (
        pkt.type === "fs.file.chunk" &&
        pkt.index != null &&
        pkt.data
      ) {
        const i = pkt.index;
        if (this.parts.has(i)) return;
        const data = Uint8Array.from(atob(pkt.data), (c) => c.charCodeAt(0));
        if (
          i < 0 ||
          i >= this.count ||
          data.length !== Math.min(32768, t.total - i * 32768)
        )
          throw Error();
        this.parts.set(i, data);
        this.progress(t, data.length);
      } else return;
      if (this.parts.size !== this.count) return;
      const blob = new Blob(
        Array.from({ length: this.count }, (_, i) =>
          this.parts.get(i)!,
        ) as BlobPart[],
      );
      const link = document.createElement("a");
      link.href = URL.createObjectURL(blob);
      link.download = t.name;
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 5000);
      this.finish(t, "completed");
    } catch {
      this.finish(t, "failed", tr("invalidFileData"));
    }
  }
}
