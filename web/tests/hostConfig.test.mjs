import assert from "node:assert/strict";
import test from "node:test";
import { DEFAULT_HOST_CONFIG, loadLocalHostFallback } from "../src/lib/prefs.ts";

test("desktop terminal defaults on and honors a saved opt-out", () => {
  assert.equal(DEFAULT_HOST_CONFIG.allow_terminal, true);
  const previous = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  try {
    for (const [raw, expected] of [[null, true], ["{}", true], ['{"allow_terminal":false}', false], ["{", false]]) {
      Object.defineProperty(globalThis, "localStorage", { configurable: true, value: { getItem: () => raw } });
      assert.equal(loadLocalHostFallback().allow_terminal, expected);
    }
  } finally {
    if (previous) Object.defineProperty(globalThis, "localStorage", previous);
    else delete globalThis.localStorage;
  }
});
