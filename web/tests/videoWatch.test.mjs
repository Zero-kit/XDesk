import { test } from "node:test";
import assert from "node:assert/strict";
import { VideoWatch } from "../src/lib/videoWatch.ts";

test("no frame, recovery and idle desktop", () => {
  const w = new VideoWatch();
  w.start(0);
  assert.equal(w.next(2999), undefined);
  assert.equal(w.next(3000), "keyframe.req");
  assert.equal(w.next(5999), undefined);
  assert.equal(w.next(6000), "capture.restart");
  assert.equal(w.next(10000), "reconnect");
  assert.equal(w.next(11000), undefined);
  assert.ok(w.show(12000));
  w.demandOnly = true;
  assert.equal(w.next(90000), undefined);
  w.packet(91000);
  assert.equal(w.next(92000), undefined);
  assert.equal(w.next(94000), "keyframe.req");
  w.resume(130000);
  assert.equal(w.next(130001), undefined);
  w.failed = true;
  assert.equal(w.next(150000), undefined);
});
