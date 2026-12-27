import assert from "node:assert/strict";
import test from "node:test";
import { canScheduleUpdate, reviewTimedOutUpdate } from "../src/components/devices/updateTaskActions.ts";

const policy = {
  device_id: "phone", update_policy_epoch: "epoch", update_channel_rev: 3, effective_update_channel: "stable",
  reported_update_channel: "stable", reported_update_channel_rev: 3, reported_update_version: "1.2.3",
  reported_build_code: 41, latest_update_task_status: "timed_out",
};
const task = { device_id: "phone", id: "old", target_version: "1.2.3", target_build_code: 42, status: "timed_out" };

test("quick and batch updates skip pending, active and timed-out tasks", () => {
  for (const status of ["pending", "downloading", "verifying", "awaiting_confirmation", "installing", "timed_out", "unknown"]) {
    assert.equal(canScheduleUpdate(status), false, status);
  }
  for (const status of ["", "satisfied", "succeeded", "failed", "canceled"]) assert.equal(canScheduleUpdate(status), true, status);
});

test("retry review requires the same timeout and an up-to-date policy receipt", () => {
  for (const current of [null, { ...task, id: "new" }, { ...task, device_id: "other" }, { ...task, status: "pending" }]) {
    assert.equal(reviewTimedOutUpdate(policy, task.id, current, policy), null);
  }
  for (const change of [{ device_id: "other" }, { update_policy_epoch: "new" }, { update_channel_rev: 4 },
    { reported_update_channel_rev: null }, { reported_update_channel: "preview" }, { reported_build_code: 0 },
    { reported_update_version: "" }, { latest_update_task_status: "installing" }]) {
    assert.equal(reviewTimedOutUpdate(policy, task.id, task, { ...policy, ...change }), null);
  }
});

test("retry review uses the refreshed version and Android build number", () => {
  const old = reviewTimedOutUpdate(policy, task.id, task, policy);
  assert.equal(old.satisfied, false);
  const installed = reviewTimedOutUpdate(policy, task.id, task, { ...policy, reported_build_code: 42 });
  assert.equal(installed.satisfied, true);
  assert.notDeepEqual(old, installed);
  const desktop = reviewTimedOutUpdate(policy, task.id, { ...task, target_build_code: 0 },
    { ...policy, reported_build_code: 0, reported_update_version: "1.3.0" });
  assert.equal(desktop.satisfied, true);
  assert.equal(desktop.version, "1.3.0");
});
