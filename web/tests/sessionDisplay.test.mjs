import test from "node:test";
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

test("session identities distinguish historical generic labels from real names", () => {
  const ua = "ONEXPLAYER · Windows (x86_64)";
  for (const name of ["XDesk 桌面客户端", "XDesk Desktop Client", "XDesk Web 控制端", ""]) {
    assert.deepEqual(sessionIdentity(name, ua), { title: "ONEXPLAYER", client: "桌面端 · Windows (x86_64)" });
  }
  assert.equal(sessionIdentity("Home PC", ua).title, "Home PC");
  assert.deepEqual(sessionIdentity("XDesk 桌面客户端", "", { hostname: "MacBook", os: "macos", arch: "aarch64" }),
    { title: "MacBook", client: "桌面端 · macOS (aarch64)" });
  const browser = "Mozilla/5.0 (Macintosh; Intel Mac OS X) Chrome/135 Safari/537 Edg/135";
  for (const name of ["XDesk Web 控制端", "XDesk Web client", "Web 控制端"]) {
    assert.deepEqual(sessionIdentity(name, browser), { title: "Edge · macOS", client: "" });
  }
  assert.deepEqual(sessionIdentity("Studio", browser), { title: "Studio", client: "Edge · macOS" });
});
