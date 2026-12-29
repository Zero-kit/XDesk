// Exercise the production app with a loopback API fixture and simulated desktop IPC.
import assert from "node:assert/strict";
import { join } from "node:path";
import { launchBrowser } from "./ui-fixture.mjs";
import { APP_VERSION, DEFAULT_SERVER_URL } from "../src/lib/product.ts";
import { DEFAULT_HOST_CONFIG } from "../src/lib/prefs.ts";

const dist = process.env.XDESK_TEST_WEB_DIST ?? "../server/internal/webui/dist";
const browser = await launchBrowser();
const errors = [];

async function fixture({ desktop = true, windows = false, previous = false, controller = false, language = "en" } = {}) {
  const page = await browser.newPage({ locale: language === "en" ? "en-US" : "zh-CN", reducedMotion: "reduce" });
  page.setDefaultTimeout(5000);
  page.on("pageerror", err => errors.push(err.message));
  const device = { id: "local", name: "Office", os: windows ? "windows" : "linux",
    allow_remote_control: !controller, online: false, version: APP_VERSION };
  const config = { ...DEFAULT_HOST_CONFIG, allow_remote_control: !controller, desktop_role: controller ? "controller" : "both",
    account_access_scope: controller ? null : JSON.stringify([DEFAULT_SERVER_URL, previous ? "previous" : "1"]) };
  const sessions = ["current", "other"].map(id => ({ id, user_id: "1", device_name: id, user_agent: "", created_at: 1, last_seen_at: 1 }));
  const api = {
    "/api/health": { status: "ok", initialized: true, registration_open: false, version: APP_VERSION },
    "/api/auth/me": { user: { id: "1", username: "demo" } },
    "/api/devices": { devices: [device] },
    "/api/devices/register": { device },
    "/api/devices/local/host-credential": { token: "xdh1.local.fixture" },
    "/api/auth/sessions": { sessions, current_session_id: "current" },
    "/api/account/sync": { sync_rev: 1, preferences: { onboarding_completed: true, language }, device_preferences: [] },
    "/api/account/update-channel": { account_update_channel: "stable", devices: [] },
  };
  const mutations = [];
  await page.addInitScript(({ desktop, config, windows }) => {
    localStorage.setItem("xdesk_auth_token", "fixture");
    if (!desktop) return;
    Object.defineProperty(navigator, "platform", { value: windows ? "Win32" : "Linux" });
    window.calls = [];
    window.saved = config;
    window.__TAURI_INTERNALS__ = { async invoke(command, args) {
      window.calls.push(command);
      if (command === "get_host_config") return window.saved;
      if (command === "update_host_config") window.saved = args.config;
      if (command === "local_device_identity") return { id: "local", credential: "fixture" };
      if (command === "get_windows_service_status") return { supported: true, installed: true, running: true };
      if (command === "host_agent_running") return false;
      if (command === "start_host_agent") return true;
      if (command === "port_forward_request") return [];
      return null;
    } };
  }, { desktop, config, windows });
  await page.route("**/*", route => {
    const request = route.request();
    const { pathname } = new URL(request.url());
    if (pathname.startsWith("/api/")) {
      if (request.method() === "DELETE" || request.method() === "PATCH") mutations.push(pathname);
      if (request.method() === "PATCH" && pathname === "/api/devices/local") {
        Object.assign(device, request.postDataJSON());
        return route.fulfill({ json: { device } });
      }
      return route.fulfill({ json: api[pathname] ?? {} });
    }
    return route.fulfill({ path: join(dist, pathname === "/" ? "index.html" : pathname) });
  });
  await page.goto("http://localhost/");
  const button = name => page.getByRole("button", { name, exact: true });
  const account = () => page.locator("nav").getByRole("button", { name: language === "en" ? "Account & security" : "账号与安全" }).click();
  if (desktop && !previous && !controller) await page.waitForFunction(() => window.calls.includes("start_host_agent"));
  if (!previous) await account();
  const dialog = page.getByRole("dialog");
  const signedOut = () => page.waitForFunction(() => !localStorage.getItem("xdesk_auth_token"));
  return { page, button, account, dialog, signedOut, mutations, device };
}

try {
  {
    const { page, button, dialog, signedOut, mutations } = await fixture({ windows: true, language: "zh" });
    await button("退出当前账号").click();
    await dialog.getByText(/仍保留此账号的无人值守授权/).waitFor();
    await dialog.getByText(/请求停止桌面端启动的被控进程/).waitFor();
    await dialog.getByText(/不会停止 Windows 系统服务/).waitFor();
    if (process.env.XDESK_SIGNOUT_SHOT) await dialog.screenshot({ path: process.env.XDESK_SIGNOUT_SHOT });
    await button("取消").click();
    assert.equal(await page.evaluate(() => localStorage.getItem("xdesk_auth_token")), "fixture");
    assert.deepEqual(mutations, []);
    assert.ok(!await page.evaluate(() => window.calls.includes("stop_host_agent")));
    await button("退出当前账号").click();
    await button("确认退出").click();
    await signedOut();
    await page.waitForFunction(() => window.calls.includes("stop_host_agent"));
    assert.equal(await page.evaluate(() => window.saved.allow_remote_control), true);
    assert.ok(!await page.evaluate(() => window.calls.includes("uninstall_windows_service")));
    assert.deepEqual(mutations, []);
    await page.close();
  }
  {
    const { page, button, account, dialog, mutations, device } = await fixture();
    device.allow_remote_control = false;
    await button("Sign out").click();
    await dialog.getByText(/server has disabled remote access/).waitFor();
    await button("Cancel").click();
    device.allow_remote_control = true;
    // A stalled server cannot erase local consent or prevent a sign-out.
    const delayed = Promise.withResolvers();
    await page.route("**/api/devices", async route => {
      await delayed.promise;
      await route.fulfill({ json: { devices: [device] } }).catch(() => {});
    }, { times: 1 });
    await button("Sign out").click();
    await dialog.getByText(/server setting could not be verified/).waitFor();
    assert.equal(await button("Confirm sign-out").isEnabled(), true);
    await button("Cancel").click();
    delayed.resolve();
    await button("Sign out").click();
    await dialog.getByText(/keep unattended access/).waitFor();
    await button("Manage remote access").click();
    const control = page.getByRole("switch", { name: "Allow remote control from this account" });
    await control.waitFor();
    assert.deepEqual(mutations, []);
    const wrote = page.waitForResponse(r => r.request().method() === "PATCH" && r.url().endsWith("/api/devices/local"));
    await control.click();
    await wrote;
    assert.equal(device.allow_remote_control, false);
    await account();
    await button("Sign out").click();
    await dialog.getByText(/will stay off/).waitFor();
    assert.equal(await dialog.getByText(/To revoke access/).count(), 0);
    await page.keyboard.press("Escape");
    await dialog.waitFor({ state: "hidden" });
    await page.evaluate(() => { window.saved = null; });
    await button("Sign out").click();
    await dialog.getByText(/Could not verify unattended access/).waitFor();
    await button("Cancel").click();
    assert.deepEqual(mutations, ["/api/devices/local"]);
    await page.close();
  }
  {
    const { page, button, dialog, mutations, signedOut } = await fixture({ controller: true });
    await page.getByRole("tab", { name: "Sessions and security" }).click();
    await button("Sign out").first().click();
    await dialog.getByText(/will stay off/).waitFor();
    assert.deepEqual(mutations, []);
    await button("Confirm sign-out").click();
    await signedOut();
    assert.deepEqual(mutations, ["/api/auth/sessions/current"]);
    await page.close();
  }
  {
    const { page, button, dialog, mutations } = await fixture({ previous: true });
    await button("Sign out").click();
    await dialog.getByText(/original server and account/).waitFor();
    assert.equal(await button("Manage remote access").count(), 0);
    await button("Cancel").click();
    await page.locator('input[value="both"]').waitFor();
    assert.deepEqual(mutations, []);
    await page.close();
  }
  {
    const { page, button, dialog, signedOut } = await fixture();
    await button("Sign out").click();
    await dialog.getByText(/keep unattended access/).waitFor();
    // Server-enforced session expiry still takes effect immediately.
    await page.evaluate(() => window.dispatchEvent(new CustomEvent("xdesk:unauthorized")));
    await signedOut();
    await dialog.waitFor({ state: "hidden" });
    await page.close();
  }
  {
    const { page, button, dialog, signedOut } = await fixture({ desktop: false });
    await button("Sign out").click();
    await signedOut();
    assert.equal(await dialog.count(), 0);
    await page.close();
  }
  assert.deepEqual(errors, []);
  console.log("Verified desktop sign-out, Windows service warning, saved access, manage and revoke, unknown settings, previous account, session removal and web sign-out.");
} finally {
  await browser.close();
}
