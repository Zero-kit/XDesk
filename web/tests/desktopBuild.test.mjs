import assert from "node:assert/strict";
import { test } from "node:test";
import { APP_VERSION } from "../src/lib/product.ts";
import { checkForUpdates } from "../src/lib/updater.ts";

const installed = "52528238397-4";
const release = { tag_name: "v" + APP_VERSION, current_build_id: installed };

test("all desktop clients use the native same-version decision and wait for their checksum", async t => {
  const nav = Object.getOwnPropertyDescriptor(globalThis, "navigator");
  const build = "52528238397-10";
  const updated_at = "2026-12-29T14:29:23Z";
  let response;
  globalThis.window = { __TAURI_INTERNALS__: { invoke: async (cmd, args) => {
    assert.equal(cmd, "check_update");
    assert.deepEqual(args, { preview: true });
    return response;
  } } };
  t.after(() => {
    delete globalThis.window;
    if (nav) Object.defineProperty(globalThis, "navigator", nav);
    else delete globalThis.navigator;
  });

  for (const [platform, userAgent, name] of [
    ["windows", "Windows", "XDesk_x64-setup.exe"],
    ["macos", "Macintosh", "XDesk_aarch64.dmg"],
    ["linux", "Linux", "XDesk_amd64.AppImage"],
  ]) {
    Object.defineProperty(globalThis, "navigator", { configurable: true, value: { userAgent } });
    const installer = { name, updated_at, download_url: "https://example.test/" + name };
    const checksum = { name: "SHA256SUMS-" + platform + ".txt", updated_at, build_id: build };
    const check = async (overrides, marker = checksum) => {
      response = { ...release, is_rebuild: true, assets: [installer, marker], ...overrides };
      return checkForUpdates(undefined, "preview");
    };

    // The web job ran on attempt 1. No JS build identity or timestamp is needed.
    for (const id of [installed, "52528238397-2"]) {
      const same = await check({ is_rebuild: false }, { ...checksum, build_id: id });
      assert.equal(same.isRebuild, false, platform);
      assert.equal(same.hasUpdate, false, platform);
      assert.equal(same.currentBuildId, installed);
      assert.equal(same.latestBuildId, id);
    }

    const next = await check({});
    assert.equal(next.isRebuild, true, platform);
    assert.equal(next.hasUpdate, true, platform);
    assert.equal(next.currentBuildId, installed);
    assert.equal(next.latestBuildId, build);
    assert.equal((await check({ current_build_id: undefined })).hasUpdate, false);
    assert.equal((await check({ is_rebuild: undefined })).hasUpdate, false);
    for (const invalid of [
      { state: "starter" },
      { build_id: undefined },
      { name: "SHA256SUMS-other.txt" },
      { updated_at: "2026-12-29T14:29:22Z" },
    ]) {
      assert.equal((await check({}, { ...checksum, ...invalid })).hasUpdate, false);
    }

    const newerVersion = await check({ tag_name: "v999.0.0", current_build_id: undefined, is_rebuild: false });
    assert.equal(newerVersion.hasUpdate, true);
    assert.equal(newerVersion.isRebuild, false);
    assert.equal(newerVersion.latestBuildId, undefined);
    const olderVersion = await check({ tag_name: "v0.0.1" });
    assert.equal(olderVersion.hasUpdate, false);
    assert.equal(olderVersion.isRebuild, false);
  }
});
