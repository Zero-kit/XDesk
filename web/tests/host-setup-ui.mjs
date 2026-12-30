// Reproduce a single registered Mac with an online worker and missing OS permissions.
import assert from "node:assert/strict";
import { join } from "node:path";
import { launchBrowser } from "./ui-fixture.mjs";
import { APP_VERSION, DEFAULT_SERVER_URL } from "../src/lib/product.ts";
import { DEFAULT_HOST_CONFIG } from "../src/lib/prefs.ts";

const browser = await launchBrowser();
try {
  for (const role of ["both", "host", "controller"]) {
    const language = role === "both" ? "zh" : "en";
    const page = await browser.newPage({
      locale: language === "zh" ? "zh-CN" : "en-US", viewport: { width: 1080, height: 710 }, reducedMotion: "reduce",
    });
    page.setDefaultTimeout(6000);
    const errors = [], writes = [];
    page.on("pageerror", err => errors.push(err.message));
    const local = { id: "local", name: "Office Mac", os: "macOS", online: true, allow_remote_control: role !== "controller", version: APP_VERSION };
    const snapshot = {
      sync_rev: 1, preferences: { onboarding_completed: false, language },
      device_preferences: [{ device_id: "remote", last_connected_at: Date.now() - 60_000 }],
    };
    const api = {
      "/api/health": { status: "ok", initialized: true, registration_open: false, version: APP_VERSION },
      "/api/auth/me": { user: { id: "1", username: "demo" } },
      "/api/devices": { devices: [local] },
      "/api/devices/register": { device: local },
      "/api/devices/local/host-credential": { token: "xdh1.local.fixture" },
      "/api/account/sync": snapshot,
      "/api/account/update-channel": { account_update_channel: "stable", devices: [] },
    };
    await page.addInitScript(config => {
      Object.defineProperty(navigator, "platform", { value: "MacIntel" });
      localStorage.setItem("xdesk_auth_token", "fixture");
      window.grants = { supported: true, screen_recording: false, accessibility: false };
      window.requests = [];
      window.starts = 0;
      window.__TAURI_INTERNALS__ = { async invoke(command, args) {
        if (command === "get_host_config") return JSON.parse(localStorage.getItem("savedRole")) ?? config;
        if (command === "update_host_config") localStorage.setItem("savedRole", JSON.stringify(args.config));
        if (command === "local_device_identity") return { id: "local", credential: "fixture" };
        // Native IPC returns a snapshot of permissions on every response.
        if (command === "get_macos_permissions") return structuredClone(window.grants);
        if (command === "open_macos_privacy_settings") window.pane = args.kind;
        if (command === "request_macos_permission") {
          window.requests.push(args.kind);
          if (args.kind === "both") window.grants.screen_recording = true;
          return structuredClone(window.grants);
        }
        if (command === "host_agent_running") return true;
        if (command === "start_host_agent") { window.starts++; return true; }
        if (command === "port_forward_request") return [];
        return null;
      } };
    }, DEFAULT_HOST_CONFIG);
    await page.route("**/*", route => {
      const req = route.request();
      const { pathname } = new URL(req.url());
      if (req.method() === "PATCH" && pathname === "/api/account/preferences") {
        writes.push(req.postDataJSON());
        Object.assign(snapshot.preferences, req.postDataJSON());
        return route.fulfill({ json: { sync_rev: ++snapshot.sync_rev } });
      }
      if (pathname.startsWith("/api/")) return route.fulfill({ json: api[pathname] ?? {} });
      return route.fulfill({ path: join(process.env.XDESK_TEST_WEB_DIST ?? "../server/internal/webui/dist", pathname === "/" ? "index.html" : pathname) });
    });
    await page.goto("http://localhost/");
    const button = name => page.getByRole("button", { name, exact: true });
    await page.locator('input[value="' + role + '"]').check();
    await button(language === "zh" ? "确认" : "Confirm").click();
    if (role === "both") {
      await page.waitForFunction(() => window.starts === 1);
      await page.getByText("本机已加入 XDesk").waitFor();
      await page.getByText("尚需开启屏幕录制和辅助功能权限。").waitFor();
      const ready = page.getByText("可被连接", { exact: true });
      assert.equal(await ready.count(), 0);
      assert.equal(await page.getByText("暂无已注册设备").count(), 0);
      assert.equal(await button("添加第一台设备").count(), 0);
      await button("添加另一台设备").waitFor();
      if (process.env.XDESK_MAC_SETUP_SCREENSHOT) await page.screenshot({ path: process.env.XDESK_MAC_SETUP_SCREENSHOT });
      await page.setViewportSize({ width: 360, height: 650 });
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      await button("系统设置").click();
      await page.waitForFunction(() => window.pane === "screen");
      await button("立即授权").click();
      await page.getByText(/尚需开启辅助功能/).waitFor();
      await button("系统设置").click();
      await page.waitForFunction(() => window.pane === "accessibility");
      assert.equal(await ready.count(), 0);
      await button("立即授权").click();
      await page.waitForFunction(() => window.requests.length === 2);
      assert.deepEqual(await page.evaluate(() => window.requests), ["both", "accessibility"]);
      await page.evaluate(() => {
        window.grants.accessibility = true;
        window.dispatchEvent(new Event("focus"));
      });
      await ready.waitFor();
      assert.equal(await button("立即授权").count(), 0);
      await page.evaluate(() => {
        window.grants.screen_recording = false;
        window.dispatchEvent(new Event("focus"));
      });
      await page.getByText(/尚需开启屏幕录制，/).waitFor();
      assert.equal(await ready.count(), 0);
      await page.evaluate(() => {
        window.grants = null;
        window.dispatchEvent(new Event("focus"));
      });
      await page.getByText(/暂时无法确认系统权限/).waitFor();
      assert.equal(await ready.count(), 0);
      api["/api/devices"].devices.push({ ...local, id: "remote", name: "Workstation", privacy_active: true });
      await page.reload();
      await page.getByText(/最近连接请求 · /).waitFor();
      assert.equal(await button("添加另一台设备").count(), 0);
      await button("立即授权").waitFor();
      // A stream reports measured RTT only in its own account, including a real zero.
      await page.evaluate(server => {
        for (const [user, ms] of [["other", 88], ["1", 0]]) {
          const ch = new BroadcastChannel("xdesk.latency." + JSON.stringify([server, user]));
          ch.postMessage({ id: "remote", ms, at: Date.now() });
          ch.close();
        }
      }, DEFAULT_SERVER_URL);
      await page.getByText("上次串流延迟 0 ms", { exact: true }).waitFor();
      assert.equal(await page.getByText("上次串流延迟 88 ms", { exact: true }).count(), 0);
    } else if (role === "host") {
      await button("Later").click();
      await button("Resume setup guide").click();
      await page.locator("nav").getByRole("button", { name: "Host settings" }).click();
      await button("Usage guide").click();
      await button("Later").waitFor();
      assert.deepEqual(writes, [], "deferring or navigating away cannot complete onboarding");
      await page.reload();
      await button("Later").waitFor();
      const completed = page.waitForResponse(r => r.url().endsWith("/api/account/preferences"));
      await button("Go to my devices").first().click();
      await completed;
      assert.deepEqual(writes, [{ onboarding_completed: true }]);
      await page.reload();
      await button("Add another device").waitFor();
      assert.equal(await button("Resume setup guide").count(), 0);
      assert.equal(await button("Later").count(), 0);
    } else {
      await page.getByText(/Incoming control is off here/).waitFor();
      assert.equal(await page.getByText("Ready for connections", { exact: true }).count(), 0);
      assert.equal(await button("Grant access now").count(), 0);
      assert.equal(await page.evaluate(() => window.starts), 0);
    }
    assert.deepEqual(errors, []);
    await page.close();
  }
  console.log("Verified Mac permission transitions, device presence, recent RTT and deferred setup.");
} finally {
  await browser.close();
}
