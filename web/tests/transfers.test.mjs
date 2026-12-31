import { createHash } from "node:crypto";
import { test } from "node:test";
import assert from "node:assert/strict";
import { setTimeout as sleep } from "node:timers/promises";
import { FILE_READ_BYTES, Transfers } from "../src/lib/transfers.ts";
import { encodeFileChunk, decodeFileChunk, FILE_UPLOAD, FILE_DOWNLOAD } from "../src/lib/fileProtocol.ts";

const digest = text => createHash("sha256").update(text).digest("hex");
const download = (id, index, text) =>
  decodeFileChunk(encodeFileChunk(FILE_DOWNLOAD, id, index, new TextEncoder().encode(text)));

test("binary file chunks match the Go frame vector at nonzero offsets", () => {
  for (const kind of [FILE_UPLOAD, FILE_DOWNLOAD]) {
    const bytes = new Uint8Array([0, 0x80, 0xff]);
    const frame = encodeFileChunk(kind, "A中", 0x1234, bytes);
    assert.deepEqual([...frame], [kind, 4, 65, 0xe4, 0xb8, 0xad, 0, 0, 0x12, 0x34, 0, 0x80, 0xff]);
    const relay = new Uint8Array([3, ...frame]);
    assert.deepEqual(decodeFileChunk(relay.subarray(1)), {
      type: kind === FILE_UPLOAD ? "file.chunk" : "fs.file.chunk", id: "A中", index: 0x1234, bytes,
    });
    assert.equal(decodeFileChunk(frame.subarray(0,10)), undefined);
    frame[1] = 0;
    assert.equal(decodeFileChunk(frame), undefined);
  }
  assert.throws(() => encodeFileChunk(FILE_UPLOAD, "X".repeat(256), 0, new Uint8Array([1])));
});

function setup(t) {
  const queue = new Transfers(),
    packets = [];
  queue.send = (text) => {
    packets.push(typeof text === "string" ? JSON.parse(text) : decodeFileChunk(text));
    return true;
  };
  t.after(() => queue.dispose());
  return { queue, packets };
}
test("batch waits for acknowledgement, retries with a new ID and ignores stale messages", async (t) => {
  const { queue: q, packets } = setup(t);
  q.add(["one", "two"].map((name) => ({ file: new File(["data"], name) })));
  await sleep(15);
  const [a, b] = q.tasks;
  assert.deepEqual(
    packets.map((p) => p.type),
    ["file.start", "file.chunk"],
  );
  assert.equal(a.state, "confirming");
  q.receive({ type: "file.ack", id: a.id, ok: true });
  await sleep(15);
  assert.equal(a.state, "completed");
  assert.equal(packets[2].name, "two");
  q.receive({ type: "file.ack", id: b.id, ok: false, error: "error" });
  assert.equal(b.state, "failed");
  q.remove(b);
  q.add([b.source]);
  assert.notEqual(q.tasks[1].id, b.id);
  q.receive({ type: "file.ack", id: b.id, ok: true });
  assert.equal(q.tasks[1].state, "transferring");
});
test("cancel under backpressure stops chunks and releases the next download", async (t) => {
  const { queue: q, packets } = setup(t);
  q.buffered = () => 1e6;
  q.add([{ file: new File(["hello"], "a") }, { path: "/b", name: "b" }]);
  await sleep(10);
  q.cancel(q.tasks[0]);
  await sleep(30);
  q.cancel(q.tasks[1]);
  assert.deepEqual(
    packets.map((p) => p.type),
    ["file.start", "file.cancel", "fs.get", "fs.get.cancel"],
  );
  q.receive({ type: "fs.file.start", id: q.tasks[1].id, size: 4, chunks: 1 });
  assert.equal(q.tasks[1].state, "cancelled");
});
test("download accounts for distinct chunks and validates sizes", (t) => {
  const { queue: q } = setup(t);
  q.add([{ path: "/b", name: "b" }]);
  const [{ id }] = q.tasks;
  q.receive({ id, type: "fs.file.start", chunks: 2, size: 32769, sha256: digest("x".repeat(32768) + "b") });
  for (let i = 0; i < 2; i++) q.receive(download(id, 1, "b"));
  assert.equal(q.tasks[0].bytes, 1);
  q.receive(download(id, 0, "short"));
  assert.equal(q.tasks[0].state, "failed");
});

test("live download rate respects manual and congestion ceilings", (t) => {
  const { queue: q, packets } = setup(t);
  q.setRate(1);
  q.add([{ path: "/a", name: "a" }]);
  q.setRate(0.125, true);
  q.setRate(2);
  q.setRate(0, true);
  assert.deepEqual(
    packets.map((p) => [p.type, p.rate]),
    [
      ["fs.get", 1048576],
      ["fs.get.rate", 131072],
      ["fs.get.rate", 2097152],
    ],
  );
});

test("local writes hold the queue until confirmed, ignore late packets and surface save errors", async t => {
  const { queue: q } = setup(t);
  let finish, attempts = 0;
  q.add([
    { path: "/a", name: "safe.txt", save: async blob => {
      attempts++;
      assert.equal(await new Blob(blob).text(), "sample");
      await new Promise(resolve => { finish = resolve; });
    } },
    { path: "/b", name: "b", save: async () => { throw Error("disk full"); } },
  ]);
  const [a, b] = q.tasks;
  q.receive({ type: "fs.file.start", id: a.id, size: 6, chunks: 1, name: "../other", sha256: digest("sample") });
  const chunk = download(a.id, 0, "sample");
  q.receive(chunk);
  q.receive(chunk);
  await sleep(5);
  assert.equal(attempts, 1);
  assert.equal(a.name, "safe.txt");
  assert.equal(a.state, "confirming");
  assert.equal(b.state, "queued");
  finish();
  await sleep(5);
  assert.equal(a.state, "completed");
  q.receive({ type: "fs.file.start", id: b.id, size: 0, chunks: 0, sha256: digest("") });
  await sleep(5);
  assert.equal(b.state, "failed");
});

test("cancellation interrupts local saving without completing the next task", async t => {
  const { queue: q } = setup(t);
  let signal;
  q.add([{ path: "/a", name: "a", save: (_, s) => {
    signal = s;
    return new Promise(resolve => s.addEventListener("abort", resolve));
  } }, { path: "/b", name: "b" }]);
  const [a,b] = q.tasks;
  q.receive({ type: "fs.file.start", id: a.id, size: 0, chunks: 0, sha256: digest("") });
  q.cancel(a);
  await sleep(5);
  assert.ok(signal.aborted);
  assert.equal(a.state, "cancelled");
  assert.equal(b.state, "transferring");
});

test("probe resumes verified uploads at the host chunk boundary", async t => {
  const {queue, packets} = setup(t);
  queue.add([{file: new File([new Uint8Array(32768), "tail"], "resume.txt"), dir: "/dest"}]);
  await sleep(20);
  const [probe] = packets;
  assert.equal(probe.type, "file.probe");
  assert.equal(probe.sha256.length, 64);
  queue.receive({ type: "file.probe.res", id: probe.id, offset: 32768 });
  await sleep(20);
  const [,start,chunk] = packets;
  assert.equal(start.offset, 32768);
  assert.equal(start.chunks, 1);
  assert.equal(start.sha256, probe.sha256);
  assert.equal(new TextDecoder().decode(chunk.bytes), "tail");
  assert.equal(queue.tasks[0].bytes, 32772);
});

test("invalid download checksum prevents saving", t => {
  const {queue} = setup(t);
  queue.add([{name:"a", path:"/a", save:async () => assert.fail()}]);
  const [{id}] = queue.tasks;
  queue.receive({type:"fs.file.start", id, size:1, chunks:1, sha256:"0".repeat(64)});
  queue.receive(download(id, 0, "a"));
  assert.equal(queue.tasks[0].state, "failed");
});

test("retry resumes a partial download and verifies the assembled data", async t => {
  const {queue, packets} = setup(t);
  const prefix = "x".repeat(32768);
  const sha256 = createHash("sha256").update(prefix + "y").digest("hex");
  let result;
  queue.add([{path: "/f", name: "f", save: async blob => { result = await new Blob(blob).text(); }}]);
  const [first] = queue.tasks;
  queue.receive({type:"fs.file.start", id:first.id, chunks:2, size:32769, sha256});
  queue.receive(download(first.id, 0, prefix));
  queue.reset();
  queue.retry(first);
  assert.equal(packets.at(-1).offset, 32768);
  const [{id}] = queue.tasks;
  queue.receive({type:"fs.file.start", id, chunks:1, size:32769, offset:32768, sha256});
  queue.receive(download(id, 0, "y"));
  await sleep(15);
  assert.equal(result, prefix+"y");
});

function mockDownloadWorker(t, suspended = false) {
  const instances = [];
  const previous = globalThis.Worker;
  globalThis.Worker = class {
    batches = [];
    hash = createHash("sha256");
    terminated = false;
    constructor() { instances.push(this); }
    terminate() { this.terminated = true; }
    postMessage(batch) {
      this.batches.push(batch?.length ?? 0);
      if (suspended) return;
      if (batch) for (const chunk of batch) this.hash.update(chunk);
      const data = batch ? null : this.hash.digest("hex");
      queueMicrotask(() => this.onmessage({ data }));
    }
  };
  t.after(() => {
    if (previous === undefined) delete globalThis.Worker;
    else globalThis.Worker = previous;
  });
  return instances;
}

test("the checksum Worker verifies resumed, out-of-order chunks in bounded batches", async t => {
  const workers = mockDownloadWorker(t);
  const { queue, packets } = setup(t);
  const chunks = Array.from({ length: 33 }, (_, index) => String.fromCharCode(65 + index).repeat(index < 32 ? 32768 : 1));
  const all = chunks.join("");
  const meta = { type: "fs.file.start", size: all.length, sha256: digest(all) };
  let save;
  const saved = new Promise(resolve => { save = resolve; });
  queue.add([{ path: "/file", name: "file", save: async parts => save(await new Blob(parts).text()) }]);
  const [first] = queue.tasks;
  queue.receive({ ...meta, id: first.id, chunks: 33 });
  queue.receive(download(first.id, 0, chunks[0]));
  queue.reset();
  queue.retry(first);
  assert.equal(packets.at(-1).offset, 32768);
  const [second] = queue.tasks;
  queue.receive({ ...meta, id: second.id, chunks: 32, offset: 32768 });
  for (let index = 32; index > 0; index--) queue.receive(download(second.id, index - 1, chunks[index]));
  assert.equal(await saved, all);
  assert.deepEqual(workers[0].batches, [32, 1, 0]);
  assert.ok(workers[0].terminated);
});

test("cancelling a download terminates checksum calculation before saving", async t => {
  const workers = mockDownloadWorker(t, true);
  const { queue } = setup(t);
  queue.add([{ path: "/file", name: "file", save: async () => assert.fail("cancelled download saved") },
             { path: "/next", name: "next" }]);
  const [first, second] = queue.tasks;
  const chunk = "x".repeat(32768);
  const checksum = digest(chunk.repeat(33));
  queue.receive({ type: "fs.file.start", id: first.id, size: 33 * 32768, chunks: 33, sha256: checksum });
  for (let index = 0; index < 33; index++) queue.receive(download(first.id, index, chunk));
  assert.deepEqual(workers[0].batches, [32]);
  queue.cancel(first);
  workers[0].onmessage({ data: checksum });
  await Promise.resolve();
  assert.equal(first.state, "cancelled");
  assert.ok(workers[0].terminated);
  assert.equal(second.state, "transferring");
});

test("upload preparation may exceed the network timeout while reads make progress", async t => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const { queue, packets } = setup(t);
  const reads = [];
  queue.add([{ file: {
    name: "slow.bin", size: 2 * FILE_READ_BYTES,
    slice(start, end) {
      return { arrayBuffer: () => new Promise(resolve => reads.push(() => resolve(new ArrayBuffer(end - start)))) };
    },
  } }]);
  for (let i = 0; i < 2; i++) {
    t.mock.timers.tick(60_000);
    assert.equal(queue.tasks[0].hashed, i * FILE_READ_BYTES);
    reads[i]();
    await Promise.resolve();
  }
  // Let the checksum promise settle without advancing the mocked timeout.
  await new Promise(setImmediate);
  assert.equal(queue.tasks[0].hashed, undefined);
  assert.deepEqual(packets.map(p => p.type), ["file.probe"]);
  assert.equal(queue.tasks[0].state, "transferring");
});

test("cancel while hashing discards late reads and keeps upload bytes at zero", async t => {
  const { queue, packets } = setup(t);
  let resume;
  queue.add([{ file: { name: "reading", size: 100,
    slice: () => ({ arrayBuffer: () => new Promise(resolve => { resume = resolve; }) }),
  } }]);
  const [task] = queue.tasks;
  assert.equal(task.hashed, 0);
  queue.cancel(task);
  resume(new ArrayBuffer(100));
  await Promise.resolve();
  assert.equal(task.state, "cancelled");
  assert.equal(task.bytes, 0);
  assert.ok(!packets.some(p => p.type === "file.start"));
});

test("an expired partial download starts from zero on retry", t => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const { queue, packets } = setup(t);
  const prefix = "x".repeat(32768);
  queue.add([{ path: "/file", name: "file" }]);
  const [task] = queue.tasks;
  queue.receive({ type: "fs.file.start", id: task.id, chunks: 2, size: 32769, sha256: digest(prefix + "y") });
  queue.receive(download(task.id, 0, prefix));
  queue.reset();
  t.mock.timers.tick(5 * 60_000);
  queue.retry(task);
  assert.equal(packets.at(-1).offset, 0);
});

test("a browser download keeps its Blob URL alive during the save handoff", t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const { queue } = setup(t);
  const revoked = [];
  const link = { click: t.mock.fn() };
  globalThis.document = { createElement: () => link };
  t.after(() => { delete globalThis.document; });
  t.mock.method(URL, "createObjectURL", () => "blob:download");
  t.mock.method(URL, "revokeObjectURL", url => revoked.push(url));
  queue.add([{ path: "/file", name: "file" }]);
  const [task] = queue.tasks;
  queue.receive({ type: "fs.file.start", id: task.id, chunks: 1, size: 1, sha256: digest("x") });
  queue.receive(download(task.id, 0, "x"));
  assert.equal(link.click.mock.callCount(), 1);
  assert.equal(task.state, "completed");
  t.mock.timers.tick(59_999);
  assert.deepEqual(revoked, []);
  t.mock.timers.tick(1);
  assert.deepEqual(revoked, ["blob:download"]);
});

test("uploads a 6 MiB file in 32 KiB chunks", { timeout: 5000 }, async t => {
  const { queue, packets } = setup(t);
  const file = new File([new Uint8Array(6 * 1024 * 1024)], "test.zip");
  queue.setRate(64);
  const started = new Promise(resolve => {
    const send = queue.send;
    queue.send = text => {
      const sent = send(text);
      if (typeof text === "string" && JSON.parse(text).type === "file.probe") resolve();
      return sent;
    };
  });
  queue.add([{ file }]);
  await started;
  const [task] = queue.tasks;
  const completed = new Promise(resolve => {
    queue.changed = () => {
      if (task.state === "confirming") resolve();
    };
  });
  queue.receive({ type: "file.probe.res", id: task.id, offset: 0 });
  await completed;
  const chunks = packets.filter(packet => packet.type === "file.chunk");
  assert.equal(chunks.length, 192);
  assert.ok(chunks.every((packet, index) => packet.bytes.length === 32768 && packet.index === index));
  queue.receive({ type: "file.ack", id: task.id, ok: true });
  assert.equal(task.state, "completed");
});

test("reports file reads separately from rejected sends and releases the queue", async t => {
  const { queue } = setup(t);
  const { tr } = await import("../src/i18n/index.ts");
  queue.send = () => { throw new Error("channel closed"); };
  queue.add([
    { file: { name: "missing.zip", size: 5, slice: () => ({ arrayBuffer: async () => { throw Error("file missing"); } }) } },
    { file: new File(["test"], "retry.zip") },
  ]);
  await sleep(15);
  assert.deepEqual(queue.tasks.map(task => task.error), [tr("uploadReadFailed"), tr("uploadSendFailed")]);
});


test("download rejects a missing digest and ignores a base64 chunk", t => {
  const { queue } = setup(t);
  queue.add([{ path: "/f", name:"f" }]);
  const [first] = queue.tasks;
  queue.receive({ type: "fs.file.start", id:first.id, chunks: 1, size: 1 });
  assert.equal(first.state, "failed");
  queue.retry(first);
  const [second] = queue.tasks;
  queue.receive({ type: "fs.file.start", id:second.id, chunks: 1, size: 1, sha256:digest("a") });
  queue.receive({ type: "fs.file.chunk", id:second.id, index: 0, data: "YQ==" });
  assert.equal(second.bytes, 0);
});

test("large uploads share the checksum worker, cancel without sending, and recover from worker errors", async t => {
  const previous = globalThis.Worker;
  const workers = [];
  globalThis.Worker = class {
    postMessage(file) { this.file = file; workers.push(this); }
    terminate() { this.closed = true; }
  };
  t.after(() => {
    if (previous === undefined) delete globalThis.Worker;
    else globalThis.Worker = previous;
  });
  const { queue, packets } = setup(t);
  const bytes = new Uint8Array(3 * FILE_READ_BYTES + 1).fill(63);
  const file = new File([bytes], "large.bin");
  queue.add([{ file }, { file }, { file }]);
  const [first, second, third] = queue.tasks;
  assert.equal(workers[0].file, file);
  workers[0].onmessage({ data: FILE_READ_BYTES });
  assert.equal(first.hashed, FILE_READ_BYTES);
  queue.cancel(first);
  assert.ok(workers[0].closed);
  await sleep(0);
  workers[0].onmessage({ data: digest(bytes) });
  assert.equal(first.state, "cancelled");
  workers[1].onmessage({ data: digest(bytes) });
  await sleep(0);
  assert.ok(workers[1].closed);
  assert.equal(packets.find(p => p.type === "file.probe")?.id, second.id);
  queue.cancel(second);
  await sleep(0);
  workers[2].onerror({ preventDefault() {} });
  for (let i = 0; i < 100 && third.hashed !== undefined; i++) await sleep(5);
  assert.ok(workers[2].closed);
  assert.equal(packets.find(p => p.type === "file.probe" && p.id === third.id)?.sha256, digest(bytes));
  assert.ok(!packets.some(p => p.id === first.id && p.type !== "file.cancel"));
});

test("upload pacing counts send time and never sleeps after the last block", async t => {
  const { queue, packets } = setup(t);
  let now = 1000;
  const waits = [];
  const timer = globalThis.setTimeout;
  t.mock.method(performance, "now", () => now);
  t.mock.method(globalThis, "setTimeout", (callback, delay, ...args) => {
    if (delay >= 1000) return timer(callback, delay, ...args);
    waits.push(delay);
    now += delay;
    return timer(callback, 0, ...args);
  });
  const send = queue.send;
  queue.send = data => {
    const ok = send(data);
    const packet = packets.at(-1);
    if (packet.type === "file.probe") {
      queueMicrotask(() => queue.receive({ type: "file.probe.res", id: packet.id, offset: 32768 }));
    }
    if (packet.type === "file.chunk") now += 120;
    return ok;
  };
  queue.setRate(0.125);
  const confirmed = new Promise(resolve => {
    queue.changed = () => {
      if (queue.tasks[0]?.state === "confirming") resolve();
    };
  });
  queue.add([{ file: new File([new Uint8Array(3 * 32768)], "paced.bin") }]);
  await confirmed;
  assert.equal(packets.filter(p => p.type === "file.chunk").length, 2);
  assert.deepEqual(waits, [130]);
});
