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
