import test from "node:test";
import { desktopPlatform, formatOsName } from "../src/lib/deviceOs.ts";
import assert from "node:assert/strict";
import { sessionActivity, sessionClient, sessionIdentity } from "../src/lib/sessionDisplay.ts";

test("Session summaries recognize native labels and browser precedence", () => {
  assert.equal(sessionClient("PC · macos (aarch64)"), "XDesk 桌面端 · macOS");
  assert.equal(sessionClient("XDesk Android 15"), "移动端 · Android");
  assert.equal(sessionClient("Mozilla/5.0 (Linux; Android 15) Chrome/135 Mobile Safari/537"), "Chrome · Android");
  assert.deepEqual(sessionIdentity("Android (2211133C)", "XDesk-Android 15"), {
    title: "Android (2211133C)", client: "移动端 · Android",
  });
  assert.equal(sessionClient("Mozilla/5.0 (Windows NT 10.0) Chrome/135 Safari/537 Edg/135"), "Edge · Windows");
  assert.equal(sessionClient("Mozilla/5.0 (iPad) Version/17 Safari/604"), "Safari · iPadOS");
  assert.equal(sessionClient(""), "未知客户端");
});

test("Session activity uses seconds and tolerates clock skew", () => {
  const now = 1700000000000;
  assert.equal(sessionActivity(now / 1000 + 5, now), "刚刚活跃");
  assert.equal(sessionActivity(now / 1000 - 300, now), "5 分钟前活跃");
  assert.equal(sessionActivity(now / 1000 - 86400, now), "1 天前活跃");
  assert.equal(sessionActivity(0, now), "活跃时间未知");
});

test("session identities use the saved name verbatim and fall back only when empty", () => {
  const ua = "ONEXPLAYER · Windows (x86_64)";
  assert.equal(sessionIdentity("XDesk Desktop Client", ua).title, "XDesk Desktop Client");
  assert.deepEqual(sessionIdentity("", ua), { title: "ONEXPLAYER", client: "桌面端 · Windows (x86_64)" });
  assert.equal(sessionIdentity("Home PC", ua).title, "Home PC");
  assert.deepEqual(sessionIdentity("", "", { hostname: "MacBook", os: "macos", arch: "aarch64" }),
    { title: "MacBook", client: "桌面端 · macOS (aarch64)" });
  const browser = "Mozilla/5.0 (Macintosh; Intel Mac OS X) Chrome/135 Safari/537 Edg/135";
  assert.deepEqual(sessionIdentity("Edge · macOS", browser), { title: "Edge · macOS", client: "" });
  assert.deepEqual(sessionIdentity("Studio", browser), { title: "Studio", client: "Edge · macOS" });
});

test("controller-only registration keeps the installer architecture outside the OS label", () => {
  for (const [os, arch, canonical] of [["macOS", "x86_64", "amd64"], ["linux", "aarch64", "arm64"], ["Windows", "x86", "386"]]) {
    const platform = desktopPlatform({ hostname: "Studio", os, arch });
    assert.equal(platform, os + " " + canonical);
    assert.equal(formatOsName(platform), formatOsName(os));
  }
});
