import assert from "node:assert/strict";
import { test } from "node:test";
import { newerDesktopBuild } from "../src/lib/desktopBuild.ts";

test("uses SHA256SUMS build_id after ten minutes and skips matching or stale manifests", () => {
  const built = "2026-12-21T16:00:00Z";
  const uploaded = "2026-12-21T16:15:00Z";
  const check = (up, manifest) =>
    newerDesktopBuild("42-1", built, up, "windows", [
      { name: "SHA256SUMS-windows.txt", updated_at: "2026-12-21T16:15:30Z", ...manifest },
    ]);

  assert.equal(check("2026-12-21T16:09:59Z", { build_id: "43-1" }), false);
  assert.equal(check(uploaded, { build_id: "42-1" }), false);
  assert.equal(check(uploaded, { build_id: "43-1" }), true);
  assert.equal(check(uploaded, { build_id: "43-1", updated_at: "2026-12-21T16:14:00Z" }), false);
  assert.equal(check(uploaded, { build_id: "" }), false);
  assert.equal(newerDesktopBuild("42-1", built, uploaded, "windows", []), false);
});
