import assert from "node:assert/strict";
import { test } from "node:test";
import { newerDesktopBuild } from "../src/lib/desktopBuild.ts";

test("offers same-version updates after ten minutes and skips the installed build", () => {
  const built = "2026-12-21T16:00:00Z";
  const check = (uploaded, assets = []) => newerDesktopBuild("42-1", built, uploaded, "windows", assets);
  const current = { name: "XDesk-build-windows-42-1.txt", updated_at: "2026-12-21T16:12:10Z" };
  const other = { name: "XDesk-build-windows-43-1.txt", updated_at: "2026-12-21T16:13:10Z" };
  assert.equal(check("2026-12-21T16:09:59Z"), false);
  assert.equal(check("2026-12-21T16:12:00Z"), true);
  assert.equal(check("2026-12-21T16:12:00Z", [current]), false);
  assert.equal(check("2026-12-21T16:13:00Z", [current, other]), true);
});
