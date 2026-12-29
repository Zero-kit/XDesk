import assert from "node:assert/strict";
import test from "node:test";
import { DirectLifecycle } from "../src/lib/directLifecycle.ts";
import { signalFailure } from "../src/lib/connectionIssue.ts";

const ready = { connection: "connected", attached: true, viewOnly: false, inputOpen: true, controlOpen: true };
function* orders(list) {
  if (!list.length) yield [];
  for (const item of list) {
    for (const rest of orders(list.filter(value => value !== item))) yield [item, ...rest];
  }
}

test("all 24 orders of transport, first frame, reliable control and real-time input enable control once", () => {
  let count = 0;
  for (const order of orders(["connection", "picture", "inputOpen", "controlOpen"])) {
    const route = new DirectLifecycle();
    const s = { ...ready, connection: "connecting", inputOpen: false, controlOpen: false };
    for (const [index, field] of order.entries()) {
      if (field !== "picture") s[field] = ready[field];
      const step = route.update(field === "picture" ? "first-frame" : "observe", s);
      assert.equal(step?.phase === "controlling", index === 3, order.join(", "));
      assert.equal(route.update("observe", s), undefined, "repeated event");
    }
    count++;
  }
  assert.equal(count, 24);
});

test("view-only, resumed input and reconnection reuse one static picture", () => {
  const route = new DirectLifecycle();
  const partial = { ...ready, controlOpen: false };
  assert.equal(route.update("first-frame", { ...partial, viewOnly: true }).phase, "viewing");
  assert.equal(route.update("observe", partial).phase, "waiting-input");
  assert.equal(route.update("observe", ready).phase, "controlling");
  const down = { ...ready, connection: "disconnected" };
  assert.equal(route.update("observe", down).phase, "interrupted");
  assert.equal(route.update("observe", down), undefined);
  assert.equal(route.update("observe", partial).phase, "waiting-input");
  assert.deepEqual(route.update("observe", ready), { phase: "controlling", restored: true });
  assert.equal(route.update("observe", ready), undefined);
});

test("a probe rechecks media and channels after asynchronous route verification", () => {
  for (const change of [{ inputOpen: false }, { controlOpen: false }, { attached: false }, { connection: "disconnected" }]) {
    const probe = new DirectLifecycle(true);
    assert.equal(probe.update("first-frame", { ...ready, inputOpen: false, viewOnly: true }).phase, "waiting-input");
    assert.equal(probe.update("observe", ready).phase, "verifying");
    assert.equal(probe.promote({ ...ready, ...change }), false);
    assert.equal(probe.probing, true);
    probe.close();
    assert.equal(probe.promote(ready), false);
  }
  const probe = new DirectLifecycle(true);
  assert.equal(probe.update("first-frame", ready).phase, "verifying");
  assert.equal(probe.promote(ready), true);
  assert.equal(probe.probing, false);
  assert.equal(probe.phase, "controlling");
  assert.equal(probe.promote(ready), false);
});

test("late events cannot reactivate a closed or failed route", () => {
  for (const probe of [false, true]) {
    const route = new DirectLifecycle(probe);
    assert.equal(route.update("first-frame", { ...ready, attached: false }).phase, "waiting-video");
    assert.equal(route.hasPicture, false);
    assert.equal(route.update("failed", ready).phase, "fallback");
    assert.equal(route.update("first-frame", ready), undefined);
    assert.equal(route.update("observe", ready), undefined);
    route.close();
    assert.equal(route.update("first-frame", ready), undefined);
    assert.equal(route.phase, "closed");
  }
});

test("only offline signaling errors retry automatically", () => {
  assert.equal(signalFailure("target_offline").retry, true);
  for (const code of ["host_remote_control_disabled", "device_not_found", "host.disconnect", "unauthorized", "unknown"]) {
    assert.equal(signalFailure(code).retry, false);
  }
  assert.equal(signalFailure("host_remote_control_disabled").nextStep, "streamPermissionHelp");
  assert.equal(signalFailure("host.disconnect").nextStep, "streamEndedHelp");
});
