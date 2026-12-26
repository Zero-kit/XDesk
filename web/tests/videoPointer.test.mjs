import test from "node:test";
import assert from "node:assert/strict";
import { visibleFrame, unlockPoint } from "../src/lib/videoPointer.ts";

test("unlock aligns to first and last video pixels inside letterboxing, including rotated video", () => {
  const box = { left: 12, top: 8, width: 800, height: 600 };
  const wide = visibleFrame(box, 1920, 1080, 0);
  assert.deepEqual(unlockPoint(wide, 0, 0), { x: 12, y: 83 });
  assert.deepEqual(unlockPoint(wide, 65535, 65535), { x: 811, y: 532 });
  assert.deepEqual(visibleFrame(box, 1080, 1920, 90), wide);
  assert.deepEqual(unlockPoint(visibleFrame(box, 600, 600, 180), 0, 0), { x: 112, y: 8 });
});

test("missing media, partial or invalid unlock coordinates never move the cursor", () => {
  const box = { left: 0, top: 0, width: 100, height: 200 };
  assert.equal(unlockPoint(visibleFrame(box, 0, 0, 0), 0, 0), undefined);
  for (const value of [undefined, null, -1, 65536, NaN, 0.2, "0"]) {
    assert.equal(unlockPoint(box, value, 0), undefined);
    assert.equal(unlockPoint(box, 0, value), undefined);
  }
});
