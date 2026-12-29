import { readFileSync } from "node:fs";
import test from "node:test";
import assert from "node:assert/strict";
import { compareSemver, displayVersion } from "../src/lib/semver.ts";
import { APP_VERSION } from "../src/lib/product.ts";
import { localPlatform } from "../src/lib/platform.ts";
import { checkForUpdates } from "../src/lib/updater.ts";

test("server labels show the release once without build metadata or raw digests", () => {
  const hash = "a1".repeat(32);
  for (const raw of ["v0.6.4-dev.3", "0.6.4-dev.3", "V0.6.4-dev.3+" + hash]) {
    assert.equal(displayVersion(raw), "0.6.4-dev.3");
  }
  for (const raw of [undefined, null, hash, "sha256:" + hash, ""]) assert.equal(displayVersion(raw), "");
});

test("compareSemver orders core and prerelease versions properly", () => {
  const cases = readFileSync(new URL("../../config/testdata/semver.tsv", import.meta.url), "utf8");
  for (const line of cases.trim().split(/\r?\n/)) {
    const [a, b, expected] = line.split("\t");
    assert.equal(compareSemver(a, b), Number(expected), line);
    assert.equal(compareSemver(b, a), expected === "0" ? 0 : -Number(expected), line);
  }
  assert.equal(compareSemver("v1.2.4", "1.2.3"), 1);
});

test("desktop update waits for the matching platform checksum manifest", async (t) => {
  const tag_name = `v${Number(APP_VERSION.split(".")[0]) + 1}.0.0`;
  const platform = localPlatform();
  const name = { windows: "XDesk-setup.exe", macos: "XDesk.dmg", linux: "XDesk.AppImage" }[platform];
  const installer = {
    name,
    browser_download_url: `https://example.test/${name}`,
    updated_at: "2026-12-22T12:00:00Z",
    state: "uploaded",
  };
  const manifest = {
    name: `SHA256SUMS-${platform}.txt`,
    updated_at: "2026-12-22T12:00:01Z",
    state: "uploaded",
  };
  let assets = [installer];
  t.mock.method(globalThis, "fetch", async (url) => {
    assert.equal(url, "https://desk.test/api/releases/stable");
    return Response.json({
      schema: 1,
      releases: [{ tag_name: "v999.0.0-dev.1", assets }, { tag_name, assets }],
    });
  });
  globalThis.window = { setTimeout, clearTimeout, location: { origin: "https://desk.test", search: "" } };
  t.after(() => { delete globalThis.window; });

  for (const releaseAssets of [
    [installer],
    [installer, { ...manifest, name: "SHA256SUMS-other.txt" }],
    [installer, { ...manifest, state: "new" }],
    [installer, { ...manifest, updated_at: "2026-12-22T11:59:59Z" }],
  ]) {
    assets = releaseAssets;
    const result = await checkForUpdates();
    assert.equal(result.hasUpdate, false);
    assert.equal(result.isBuilding, true);
  }

  const server = await checkForUpdates(APP_VERSION);
  assert.equal(server.hasUpdate, true);
  assert.equal(server.isBuilding, false);

  assets = [installer, manifest];
  const result = await checkForUpdates();
  assert.equal(result.hasUpdate, true);
  assert.equal(result.isBuilding, false);
});

test("update checks ignore drafts in stable and preview manifests", async (t) => {
  const requests = [];
  t.mock.method(globalThis, "fetch", async (url) => {
    requests.push(String(url));
    return Response.json({
      schema: 1,
      releases: [
        { tag_name: "v999.0.0", draft: true },
        { tag_name: "v999.0.0foo" },
        { tag_name: "v998.0.0-rc.2", draft: true },
        { tag_name: "v3.0.0-rc.1" },
        { tag_name: "v2.0.0" },
      ],
    });
  });
  globalThis.window = { setTimeout, clearTimeout, location: { origin: "https://desk.test", search: "" } };
  t.after(() => { delete globalThis.window; });

  assert.equal((await checkForUpdates(undefined, "stable")).latestVersion, "2.0.0");
  assert.equal((await checkForUpdates(undefined, "preview")).latestVersion, "3.0.0-rc.1");
  assert.equal((await checkForUpdates(APP_VERSION, "preview")).latestVersion, "2.0.0");
  assert.equal(requests[1], "https://desk.test/api/releases/preview");
});

test("Windows ignores ordinary executables and component installers in the current manifest", async t => {
  const nav = Object.getOwnPropertyDescriptor(globalThis, "navigator");
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: {userAgent: "Windows", platform: "Win32"} });
  globalThis.window = { setTimeout, clearTimeout, location: { origin: "https://desk.test", search: "" } };
  t.after(() => {
    if (nav) Object.defineProperty(globalThis, "navigator", nav);
    else delete globalThis.navigator;
    delete globalThis.window;
  });
  const names = ["XDesk-tool.exe", "XDesk-host-setup.exe", "different.msi"];
  const updated_at = "2026-12-22T12:00:00Z";
  t.mock.method(globalThis, "fetch", async () => Response.json({
    schema: 1,
    releases: [{ tag_name: "v999.0.0", assets: [
      ...names.map(name => ({name, updated_at, browser_download_url: "https://example.test/" + name})),
      { name: "SHA256SUMS-windows.txt", updated_at },
    ] }],
  }));
  assert.equal((await checkForUpdates()).hasUpdate, false);
  names.push("XDesk_999_x64.msi");
  assert.match((await checkForUpdates()).downloadUrl, /x64\.msi$/);
  names.push("XDesk_999_x64-setup.exe");
  assert.match((await checkForUpdates()).downloadUrl, /-setup\.exe$/);
});

test("version history de-duplicates and separates newer release tags", async () => {
  const { splitExternalReleaseTags } = await import("../src/lib/releaseHistory.ts");
  const tags = ["v0.6.4", "v0.6.4", "v0.6.5-dev.2", "v0.6.5-dev.10", "v0.6.2", "v0.6.3", "v0.6.6-.", undefined, ["v8.0.0"]];
  const known = new Set(["v0.6.3"]);
  assert.deepEqual(splitExternalReleaseTags(tags, known, "0.6.3", true), {
    newer: ["v0.6.5-dev.10", "v0.6.5-dev.2", "v0.6.4"],
    older: ["v0.6.2"],
  });
  assert.deepEqual(splitExternalReleaseTags(tags, known, "0.6.3", false), {
    newer: ["v0.6.4"],
    older: ["v0.6.2"],
  });
});

test("version history only links to a usable repository URL", async () => {
  const { normalizeReleaseSource } = await import("../src/lib/releaseHistory.ts");
  assert.equal(normalizeReleaseSource(" https://github.com/Zero-kit/XDesk/// "), "https://github.com/Zero-kit/XDesk");
  for (const source of ["", "javascript:alert(1)", "https://user@github.com/org/repo", "https://github.com/org/repo?x=1", "https://github.com/"]) {
    assert.equal(normalizeReleaseSource(source), null, source);
  }
});
