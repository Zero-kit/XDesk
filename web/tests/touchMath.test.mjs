import { test } from "node:test";
import assert from "node:assert/strict";
import {
  applyTrackpadAcceleration,
  clampViewport,
  zoomAroundPoint,
  invertViewportPoint,
  computeAutoPan,
} from "../src/lib/touchMath.ts";

test("trackpad acceleration dampens slow moves and accelerates fast flicks", () => {
  const slow = applyTrackpadAcceleration(2, 0, 20); // 0.1 px/ms
  assert.ok(slow.dx > 1.0 && slow.dx < 1.8, `expected dampened slow dx, got ${slow.dx}`);

  const fast = applyTrackpadAcceleration(40, 0, 16); // 2.5 px/ms
  assert.ok(fast.dx > 90 && fast.dx <= 114, `expected accelerated fast dx, got ${fast.dx}`);
});

test("clampViewport enforces scale and pan bounds", () => {
  const reset = clampViewport(0.5, -100, -100, 400, 800);
  assert.deepEqual(reset, { scale: 1, tx: 0, ty: 0 });

  const clamped = clampViewport(2, -999, 50, 400, 800);
  assert.deepEqual(clamped, { scale: 2, tx: -400, ty: 0 });
});

test("zoomAroundPoint preserves focal point content coordinate", () => {
  const vp = { scale: 1, tx: 0, ty: 0 };
  const next = zoomAroundPoint(vp, 2, 150, 200, 0, 0, 400, 800);
  const inv = invertViewportPoint(next, 150, 200);
  assert.ok(Math.abs(inv.x - 150) < 0.01);
  assert.ok(Math.abs(inv.y - 200) < 0.01);
});

test("computeAutoPan shifts zoomed viewport when cursor nears edge", () => {
  const vp = { scale: 2, tx: -100, ty: -100 };
  const panned = computeAutoPan(vp, 240, 150, 400, 800);
  assert.ok(panned.tx < vp.tx, `expected tx to pan left, got ${panned.tx} vs ${vp.tx}`);
});
