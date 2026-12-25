import assert from "node:assert/strict";
import test from "node:test";
import { preferencesForDevice, updateDevicePreference } from "../src/lib/devicePreferences.ts";
import { openAccountSync } from "../src/lib/accountSync.ts";
import { DEFAULT_PREFS } from "../src/lib/prefs.ts";

test("device stream overrides do not leak to other devices or erase local device pinning", (t) => {
  const values = new Map();
  const previous = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, "localStorage", previous);
    else delete globalThis.localStorage;
  });
  Object.defineProperty(globalThis, "localStorage", { configurable: true, value: {
    getItem: key => values.get(key) ?? null,
    setItem: (key, value) => values.set(key, value),
  } });
  globalThis.window = Object.assign(new EventTarget(), { setTimeout, clearTimeout });
  const session = openAccountSync("https://example.test", "test-account", {
    fetch: async () => ({ sync_rev: 0, preferences: {}, device_preferences: [] }),
    patch: async () => ({ sync_rev: 1 }),
  });
  t.after(() => {
    session();
    delete globalThis.window;
  });
  updateDevicePreference("A", { favorite: true, stream: { chroma: "444", fpsCap: 60 } });
  updateDevicePreference("B", { stream: { fpsCap: 120, smartMouseMode: "relative" } });
  const updated = updateDevicePreference("A", { stream: { quality: "original" } });
  assert.equal(updated.A.favorite, true);
  const a = preferencesForDevice("A", DEFAULT_PREFS);
  const b = preferencesForDevice("B", DEFAULT_PREFS);
  assert.deepEqual([a.quality, a.chroma, a.fpsCap, a.smartMouseMode], ["original", "444", 60, "auto"]);
  assert.deepEqual([b.quality, b.chroma, b.fpsCap, b.smartMouseMode], ["balanced", "420", 120, "relative"]);
  assert.deepEqual(preferencesForDevice("unknown", DEFAULT_PREFS), DEFAULT_PREFS);
});
