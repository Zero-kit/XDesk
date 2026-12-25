import { test } from "node:test";
import assert from "node:assert/strict";
import { setTimeout as sleep } from "node:timers/promises";
import { Transfers } from "../src/lib/transfers.ts";
import { menuPlacement } from "../src/lib/menuPlacement.ts";

function setup(t) {
  const queue = new Transfers(),
    packets = [];
  queue.send = (text) => {
    packets.push(JSON.parse(text));
    return true;
  };
  t.after(() => queue.reset());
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
  q.receive({ id, type: "fs.file.start", chunks: 2, size: 32769 });
  for (let i = 0; i < 2; i++) q.receive({ id, type: "fs.file.chunk", index: 1, data: btoa("b") });
  assert.equal(q.tasks[0].bytes, 1);
  q.receive({ id, type: "fs.file.chunk", index: 0, data: btoa("short") });
  assert.equal(q.tasks[0].state, "failed");
});
test("menu flips above a lower-right anchor and clamps within narrow screens", () => {
  const r = menuPlacement({ left: 305, right: 332, top: 310, bottom: 340 }, 180, 198, 350, 360);
  assert.equal(r.left, 152);
  assert.equal(r.top, 106);
  const tall = menuPlacement({ left: 0, right: 20, top: 60, bottom: 80 }, 200, 600, 320, 400);
  assert.equal(tall.left, 8);
  assert.equal(tall.top + tall.maxHeight, 392);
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
  q.receive({ type: "fs.file.start", id: a.id, size: 6, chunks: 1, name: "../other" });
  const chunk = { type: "fs.file.chunk", id: a.id, index: 0, data: btoa("sample") };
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
  q.receive({ type: "fs.file.start", id: b.id, size: 0, chunks: 0 });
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
  q.receive({ type: "fs.file.start", id: a.id, size: 0, chunks: 0 });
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
  assert.equal(atob(chunk.data), "tail");
  assert.equal(queue.tasks[0].bytes, 32772);
});

test("invalid download checksum prevents saving", t => {
  const {queue} = setup(t);
  queue.add([{name:"a", path:"/a", save:async () => assert.fail()}]);
  const [{id}] = queue.tasks;
  queue.receive({type:"fs.file.start", id, size:1, chunks:1, sha256:"0".repeat(64)});
  queue.receive({type:"fs.file.chunk", id, index:0, data:btoa("a")});
  assert.equal(queue.tasks[0].state, "failed");
});

test("retry resumes a partial download and verifies the assembled data", async t => {
  const {createHash} = await import("node:crypto");
  const {queue, packets} = setup(t);
  const prefix = "x".repeat(32768);
  const sha256 = createHash("sha256").update(prefix + "y").digest("hex");
  let result;
  queue.add([{path: "/f", name: "f", save: async blob => { result = await new Blob(blob).text(); }}]);
  const [first] = queue.tasks;
  queue.receive({type:"fs.file.start", id:first.id, chunks:2, size:32769, sha256});
  queue.receive({type:"fs.file.chunk", id:first.id, index:0, data:btoa(prefix)});
  queue.reset();
  queue.retry(first);
  assert.equal(packets.at(-1).offset, 32768);
  const [{id}] = queue.tasks;
  queue.receive({type:"fs.file.start", id, chunks:1, size:32769, offset:32768, sha256});
  queue.receive({type:"fs.file.chunk", id, index:0, data:btoa("y")});
  await sleep(15);
  assert.equal(result, prefix+"y");
});

test("uploads a 6 MiB file in 32 KiB chunks", { timeout: 5000 }, async t => {
  const { queue, packets } = setup(t);
  const file = new File([new Uint8Array(6 * 1024 * 1024)], "test.zip");
  queue.setRate(64);
  const started = new Promise(resolve => {
    const send = queue.send;
    queue.send = text => {
      const sent = send(text);
      if (JSON.parse(text).type === "file.probe") resolve();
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
  assert.ok(chunks.every(packet => atob(packet.data).length === 32768));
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
