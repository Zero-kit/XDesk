import assert from "node:assert/strict";
import test from "node:test";
import { DEFAULT_HOST_CONFIG, RESTRICTED_HOST_CONFIG, DEFAULT_PREFS, loadControllerPrefs, needsDesktopRole } from "../src/lib/prefs.ts";

test("fresh desktops wait for a role with all optional permissions off", () => {
  assert.equal(DEFAULT_HOST_CONFIG.desktop_role, "pending");
  assert.equal(DEFAULT_HOST_CONFIG.allow_remote_control, false);
  assert.equal(DEFAULT_HOST_CONFIG.allow_terminal, false);
  assert.equal(DEFAULT_HOST_CONFIG.auto_start, false);
  assert.equal(DEFAULT_HOST_CONFIG.disable_files, true);
  assert.equal(DEFAULT_HOST_CONFIG.port_forward.enabled, false);
  assert.equal(DEFAULT_HOST_CONFIG.virtual_display, false);
});

test("startup waits for native host permissions", () => {
  const initial = RESTRICTED_HOST_CONFIG;
  assert.equal(initial.allow_remote_control, false);
  assert.equal(initial.auto_start, false);
  assert.equal(initial.allow_terminal, false);
  assert.equal(initial.disable_files, true);
  assert.equal(initial.port_forward.enabled, false);
});

test("the mouse aggregation setting stays inside the 2–4 ms range", () => {
  for (const ms of [0, 1, 2, 3, 4, 5, 100, "4"]) {
    const raw = JSON.stringify({ pollingAggregationMs: ms });
    const previous = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
    try {
      Object.defineProperty(globalThis, "localStorage", { configurable: true, value: { getItem: () => raw } });
      assert.equal(loadControllerPrefs().pollingAggregationMs, [2, 3, 4].includes(ms) ? ms : DEFAULT_PREFS.pollingAggregationMs);
    } finally {
      if (previous) Object.defineProperty(globalThis, "localStorage", previous);
      else delete globalThis.localStorage;
    }
  }
});

test("only confirmed roles for this installation can skip setup", () => {
  const scope = JSON.stringify(["https://desk.test", "1"]);
  for (const role of [null, "pending", "host", "both", "controller"]) {
    assert.equal(needsDesktopRole({ ...DEFAULT_HOST_CONFIG, desktop_role: role, allow_remote_control: true }, scope), true);
  }
  assert.equal(needsDesktopRole({ ...DEFAULT_HOST_CONFIG, desktop_role: "controller" }, scope), false);
  for (const role of ["host", "both"]) {
    const approved = { ...DEFAULT_HOST_CONFIG, desktop_role: role, account_access_scope: scope };
    assert.equal(needsDesktopRole(approved, scope), false);
    assert.equal(needsDesktopRole({ ...approved, allow_remote_control: true }, scope), false);
    assert.equal(needsDesktopRole(approved, JSON.stringify(["https://desk.test", "2"])), true);
    assert.equal(needsDesktopRole(approved, JSON.stringify(["https://other.test", "1"])), true);
  }
});
