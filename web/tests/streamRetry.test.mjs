import { test } from "node:test";
import assert from "node:assert/strict";
import { StreamRetry } from "../src/lib/streamRetry.ts";

test("coalesce disconnects, back off, reset on recovery and cancel on exit", (t) => {
  t.mock.timers.enable({apis: ["setTimeout"]});
  const retry = new StreamRetry();
  let calls = 0;
  const schedule = () => retry.schedule(() => calls++);
  for (const delay of [3000,6000,12000,24000,30000,30000]) {
    const before = calls;
    schedule();
    schedule();
    t.mock.timers.tick(delay - 1);
    assert.equal(calls, before);
    t.mock.timers.tick(1);
    assert.equal(calls, before + 1);
  }
  schedule();
  retry.reset();
  schedule();
  t.mock.timers.tick(3000);
  assert.equal(calls, 7);
  schedule();
  retry.cancel();
  t.mock.timers.tick(60000);
  assert.equal(calls, 7);
});
