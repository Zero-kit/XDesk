import test from "node:test";
import assert from "node:assert/strict";
import { planBatches, validateInventory, verifyBatch } from "../src/lib/upgradeBatches.ts";

const target = "v0.6.4";
function host(id, owner = "one") {
  return { id, name: "Desk", owner, os: "linux", version: "0.6.4-dev.3", has_grant: true, online: true,
    status: "account_access_seen", action: "candidate" };
}
function inventory() {
  return { target, minimum_host: "v0.6.4-dev.3", maximum_target: target, target_in_window: true, at_risk: 2, disabled: 1,
    hosts: [host("pilot"), host("a"), host("b"), host("c"), host("d"), host("e", "two"), host("f", "two"),
      { ...host("ready"), version: target.slice(1), action: "current" },
      { ...host("off"), status: "offline", online: false, action: "review" },
      { ...host("local"), status: "approval_required", has_grant: false, online: false, action: "local_required" }] };
}

test("one recoverable pilot then up to three hosts per owner, excluding current or at-risk hosts", () => {
  const report = inventory();
  assert.ok(validateInventory(report, target));
  const plan = planBatches(report.hosts, "pilot");
  assert.deepEqual(plan.map(group => group.map(h => h.id)), [["pilot"], ["a", "b", "c"], ["d"], ["e", "f"]]);
  for (const id of ["", "off", "local", "ready", "missing"]) assert.deepEqual(planBatches(report.hosts, id), []);
});

test("reject stale or incomplete inventories and false claims of readiness", () => {
  const original = inventory();
  for (const delta of [{ target: "v0.6.5" }, { maximum_target: undefined }, { target_in_window: false },
    { minimum_host: "v0.6.4" }, { at_risk: 0 }, { disabled: -1 }, { hosts: [...original.hosts, host("a")] }]) {
    assert.equal(validateInventory({ ...original, ...delta }, target), false);
  }
  for (const delta of [{ version: "0.6.4-dev.2" }, { version: target }, { action: "current" }, { online: false },
    { status: "legacy" }, { has_grant: false }, { owner: null }]) {
    const invalid = inventory();
    Object.assign(invalid.hosts[0], delta);
    assert.equal(validateInventory(invalid, target), false);
  }
});

test("check all prior batches, stop on regression, owner or inventory changes", () => {
  const original = inventory();
  const required = planBatches(original.hosts, "pilot").slice(0, 2).flat();
  const after = inventory();
  for (const h of after.hosts.slice(0, 4)) Object.assign(h, { action: "current", version: target.slice(1) });
  assert.deepEqual(verifyBatch(original, after, required), []);
  after.hosts[0] = { ...after.hosts[0], action: "review", status: "offline", online: false };
  after.at_risk++;
  assert.deepEqual(verifyBatch(original, after, required), ["pilot"]);
  after.hosts[1].owner = "two";
  assert.equal(verifyBatch(original, after, required), "changed");
  after.hosts.splice(1, 1);
  assert.equal(verifyBatch(original, after, required), "changed");
});
