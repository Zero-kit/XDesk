import { test } from "node:test";
import assert from "node:assert/strict";
import { shouldSwapCmdCtrl } from "../src/lib/deviceOs.ts";
import {
  applyDesktopServerTlsState,
  getServerTransportBaseUrl,
  desktopServerPin,
  localPlatform,
  normalizeServerUrl,
  primaryShortcut,
} from "../src/lib/platform.ts";
import { toolWindowTarget } from "../src/lib/toolWindow.ts";

test("local shortcuts and automatic remote modifier mapping", () => {
  const original = Object.getOwnPropertyDescriptor(globalThis, "navigator");
  try {
    for (const [platform, os, key] of [
      ["MacIntel", "macos", "⌘⇧H"],
      ["Win32", "windows", "Ctrl+Shift+H"],
      ["Linux x86_64", "linux", "Ctrl+Shift+H"],
    ]) {
      Object.defineProperty(globalThis, "navigator", { configurable: true, value: { platform } });
      assert.equal(localPlatform(), os);
      assert.equal(primaryShortcut("H", true), key);
      for (const remote of ["macOS", "darwin", "windows", "linux"]) {
        const apple = os === "macos";
        assert.equal(shouldSwapCmdCtrl("auto", apple, remote), apple !== ["darwin", "macOS"].includes(remote));
        assert.equal(shouldSwapCmdCtrl("on", apple, remote), true);
        assert.equal(shouldSwapCmdCtrl("off", apple, remote), false);
      }
    }
  } finally {
    if (original) Object.defineProperty(globalThis, "navigator", original);
    else delete globalThis.navigator;
  }
});

test("desktop and web route the same tools and reject unknown names", () => {
  try {
    for (const tool of ["workspace", "terminal", "files"]) {
      globalThis.window = { location: { search: "?" + tool + "=pc%2F1" } };
      const expected = { deviceId: "pc/1", tool };
      assert.deepEqual(toolWindowTarget(), expected);
      window.location.search = "";
      window.__XDESK_TOOL_MODE__ = tool;
      window.__XDESK_TOOL_DEVICE_ID__ = "pc/1";
      assert.deepEqual(toolWindowTarget(), expected);
    }
    window.__XDESK_TOOL_MODE__ = "unknown";
    assert.equal(toolWindowTarget(), null);
  } finally {
    delete globalThis.window;
  }
});

test("server addresses use HTTPS for a bare host and preserve explicit transports and base paths", () => {
  for (const [input, expected] of [
    [" Desk.Example.test:8443/ ", "https://desk.example.test:8443"],
    ["https://Desk.Example.test:443/xdesk///", "https://desk.example.test/xdesk"],
    ["[fd00::2]:8080", "https://[fd00::2]:8080"],
    ["HTTP://127.0.0.1:8080/", "http://127.0.0.1:8080"],
  ]) assert.equal(normalizeServerUrl(input), expected);
  for (const input of ["", " ", "http://", "https:///desk.test", "ftp://example.test", "wss://example.test",
    "desk.test:0", "desk.test:65536", "desk.test:", "desk.test/a b", "test@desk.test",
    "desk.test?x", "https://desk.test/#", "https://desk.test\\path", "http://@desk.test"]) {
    assert.equal(normalizeServerUrl(input), null, input);
  }
});

test("desktop certificate pin covers the full HTTPS origin and preserves each path", () => {
  const originalWindow = globalThis.window;
  try {
    globalThis.window = { __TAURI_INTERNALS__: {} };
    applyDesktopServerTlsState({
      server_url: "https://desk.example:443/App/",
      certificate_sha256: "AB".repeat(32),
      proxy_base_url: "http://127.0.0.1:45678/App",
    });
    assert.equal(desktopServerPin("HTTPS://DESK.EXAMPLE/App"), "AB".repeat(32));
    assert.equal(desktopServerPin("https://desk.example/app"), "AB".repeat(32));
    assert.equal(getServerTransportBaseUrl("HTTPS://DESK.EXAMPLE/App"), "http://127.0.0.1:45678/App");
    assert.equal(getServerTransportBaseUrl("https://desk.example/app"), "http://127.0.0.1:45678/app");

    applyDesktopServerTlsState({
      server_url: "https://[FD00:0000::1]:8443",
      certificate_sha256: "AB".repeat(32),
      proxy_base_url: "http://127.0.0.1:45678",
    });
    assert.equal(desktopServerPin("https://[fd00::1]:8443/"), "AB".repeat(32));
    assert.equal(getServerTransportBaseUrl("https://[fd00::1]:8443/"), "http://127.0.0.1:45678");
    assert.equal(desktopServerPin("https://[fd00::1]"), null);
    assert.equal(desktopServerPin("http://[fd00::1]:8443"), null);
    applyDesktopServerTlsState({server_url: "https://desk.example", certificate_sha256: "AB".repeat(32)});
    assert.throws(() => getServerTransportBaseUrl("https://desk.example"));
  } finally {
    applyDesktopServerTlsState(null);
    if (originalWindow === undefined) delete globalThis.window;
    else globalThis.window = originalWindow;
  }
});
