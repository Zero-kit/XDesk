// Exercise the built app with a local, deterministic server and a desktop IPC fixture.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { join } from "node:path";
import { APP_VERSION, DEFAULT_SERVER_URL } from "../src/lib/product.ts";
import { DEFAULT_HOST_CONFIG } from "../src/lib/prefs.ts";

const { chromium } = createRequire(import.meta.url)("playwright");
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage({ locale: "en-US", reducedMotion: "reduce" });
  page.setDefaultTimeout(4000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.addInitScript(defaults => {
    AbortSignal.timeout = undefined;
    localStorage.setItem("xdesk_auth_token", "fixture");
    window.calls = [];
    let writes = 0;
    let startupFailed = true;
    window.__TAURI_INTERNALS__ = {
      async invoke(command, args) {
        window.calls.push(command);
        if (command === "port_forward_request") return [];
        if (command === "host_session_count") return 0;
        if (command === "get_host_config") return defaults;
        if (command === "sync_auto_start") {
          if (args.retry) startupFailed = false;
          if (startupFailed) throw new Error("OS denied registration");
          return;
        }
        if (command === "local_device_identity") return { id: "local", credential: "fixture" };
        if (command === "host_agent_running") return defaults.allow_remote_control;
        if (command === "update_host_config") {
          if (args.config.auto_start !== defaults.auto_start) throw "auto_start: denied";
          if (++writes === 2) throw new Error("Test write failure");
          await new Promise(resolve => { window.finishWrite = resolve; });
          defaults = args.config;
        }
        return null;
      },
    };
  }, { ...DEFAULT_HOST_CONFIG, allow_remote_control: true });

  const api = {
    "/api/health": { status: "ok", initialized: true, registration_open: true, version: APP_VERSION },
    "/api/auth/me": { user: { id: "1", username: "demo" } },
    "/api/auth/sessions": { sessions: [] },
    "/api/devices": { devices: [] },
    "/api/account/sync": { sync_rev: 0, preferences: { onboarding_completed: true, language: "en" }, device_preferences: [] },
    "/api/account/update-channel": { account_update_channel: "stable", devices: [] },
  };
  let releaseHealth;
  const blocked = new Promise(resolve => { releaseHealth = resolve; });
  let changingServer = false;
  let attempts = 0;
  let healthAuth;
  const probes = [];
  let releaseProbe;
  const delayedProbe = new Promise(resolve => { releaseProbe = resolve; });
  await page.route("**/*", async route => {
    const req = route.request();
    const { origin, pathname } = new URL(req.url());
    if (pathname.startsWith("/api/") && origin === "http://localhost") return route.abort();
    if (pathname === "/api/health" && origin !== DEFAULT_SERVER_URL) {
      probes.push([origin, req.headers().authorization, req.headers().cookie]);
      if (origin === "https://proxy.test") return route.fulfill({ contentType: "text/html", body: "<html></html>" });
      if (origin === "https://redirect.test") return route.fulfill({ status: 307, headers: { location: "https://second.test/api/health" } });
      if (origin === "https://slow.test") {
        await delayedProbe;
        return route.fulfill({ json: api[pathname] });
      }
    }
    if (!["http://localhost", DEFAULT_SERVER_URL, "https://second.test"].includes(origin)) return route.abort();
    if (pathname === "/api/health") {
      healthAuth = req.headers().authorization;
      await blocked;
    }
    if (changingServer && pathname === "/api/auth/me" && ++attempts === 1) {
      return route.fulfill({ status: 503, json: {} });
    }
    if (pathname.startsWith("/api/")) return route.fulfill({ json: api[pathname] ?? {} });
    if (pathname.startsWith("/assets/AuditLogsPage-")) return route.abort();
    return route.fulfill({ path: join("../server/internal/webui/dist", pathname === "/" ? "index.html" : pathname) });
  });
  await page.goto("http://localhost/");
  const nav = page.locator("nav");
  // A valid session can start the desktop host while health is still pending.
  await page.waitForFunction(() => window.calls.includes("start_host_agent"));
  releaseHealth();
  await page.getByRole("button", { name: /About XDesk/ }).first().click();
  await page.locator("#about-xdesk:focus").waitFor();
  await nav.getByRole("button", { name: "Host settings" }).click();
  const startupFailure = page.getByText(/apply the login startup setting/);
  await startupFailure.waitFor();
  await page.getByRole("button", { name: "Retry", exact: true }).click();
  await startupFailure.waitFor({ state: "hidden" });
  const startup = page.getByRole("switch", { name: "Start in background at login" });
  const startupPrevious = await startup.getAttribute("aria-checked");
  await startup.click();
  await page.getByRole("alert").filter({ hasText: /apply the login startup setting/ }).waitFor();
  assert.equal(await startup.getAttribute("aria-checked"), startupPrevious);
  const control = page.getByRole("switch", { name: "Allow remote control from this account" });
  const badge = page.getByRole("switch", { name: "Show remote session badge" });
  await control.click();
  await page.waitForFunction(() => window.finishWrite !== undefined);
  await badge.click();
  const patch = page.waitForRequest(r => r.method() === "PATCH" && r.url().endsWith("/api/devices/local"));
  await page.evaluate(() => window.finishWrite());
  await page.getByRole("alert").filter({ hasText: /Previous settings restored/ }).waitFor();
  assert.equal((await patch).postDataJSON().allow_remote_control, false);
  assert.equal(await control.getAttribute("aria-checked"), "false");
  assert.equal(await badge.getAttribute("aria-checked"), "true");
  assert.ok(await page.evaluate(() => window.calls.includes("stop_host_agent")));
  assert.deepEqual(errors, []);

  // Simulate a chunk removed by a rolling deployment, without losing the shell.
  await nav.getByRole("button", { name: "Audit log" }).click();
  await page.getByRole("button", { name: "Reload page" }).waitFor();
  await nav.getByRole("button", { name: "My devices" }).click();
  await page.getByRole("button", { name: "Reload page" }).waitFor({ state: "detached" });

  // An old session must not recover once a user starts choosing a new server.
  changingServer = true;
  await page.clock.install();
  await page.reload();
  await page.locator('input[type="password"]').fill("local-example");
  await page.getByRole("button", { name: "Custom server address" }).click();
  await page.clock.fastForward(3500);
  const draft = page.locator('input[type="url"]');
  for (const host of ["proxy.test", "redirect.test", "unreachable.test"]) {
    await draft.fill(host);
    await draft.press("Enter");
    await page.getByRole("alert").waitFor();
    assert.equal(await page.locator('input[type="password"]').inputValue(), "local-example");
    assert.equal(await page.evaluate(() => localStorage.getItem("xdesk_auth_token")), "fixture");
    assert.equal(await page.evaluate(() => window.calls.includes("set_custom_server_url")), false);
  }
  await draft.fill("slow.test");
  await draft.press("Enter");
  await page.getByRole("button", { name: "Testing…" }).waitFor();
  await draft.press("Escape");
  await draft.waitFor({ state: "detached" });
  await page.getByRole("button", { name: "Custom server address" }).click();
  await draft.fill("second.test");
  await page.getByRole("button", { name: "Test and save" }).click();
  await draft.waitFor({ state: "detached" });
  releaseProbe();
  await page.getByRole("button", { name: "Sign in", exact: true }).waitFor();
  assert.equal(await page.locator('input[type="password"]').inputValue(), "");
  assert.equal(await page.evaluate(() => localStorage.getItem("xdesk_auth_token")), null);
  assert.equal(attempts, 1);
  assert.equal(healthAuth, undefined);
  assert.equal(await page.evaluate(() => localStorage.getItem("xdesk_custom_server_url")), "https://second.test");
  assert.equal(await page.evaluate(() => window.calls.filter(c => c === "set_custom_server_url").length), 1);
  assert.deepEqual(probes, ["proxy", "redirect", "unreachable", "slow", "second"].map(name => ["https://" + name + ".test", undefined, undefined]));

  // A fresh installation can edit the address during a slow first probe.
  const fresh = await browser.newPage({ reducedMotion: "reduce", locale: "en-US", viewport: { width: 390, height: 720 } });
  fresh.setDefaultTimeout(4000);
  let resolveFirst;
  const first = new Promise(resolve => { resolveFirst = resolve; });
  let tries = 0;
  await fresh.route("**/*", async route => {
    const { pathname } = new URL(route.request().url());
    if (pathname === "/api/health") {
      if (++tries === 1) {
        await first;
        return route.fulfill({ json: { status: "ok", version: "   ", initialized: false, registration_open: true } });
      }
      return route.fulfill({ json: api[pathname] });
    }
    return route.fulfill({ path: join("../server/internal/webui/dist", pathname === "/" ? "index.html" : pathname) });
  });
  await fresh.goto("http://localhost/?mode=desktop");
  await fresh.getByRole("button", { name: "Custom server address" }).click();
  await fresh.locator('input[type="url"]').press("Escape");
  resolveFirst();
  const submit = fresh.getByRole("button", { name: "Sign in", exact: true });
  await fresh.getByRole("button", { name: "Retry connection" }).waitFor();
  assert.ok(await submit.isDisabled());
  await fresh.getByRole("button", { name: "Retry connection" }).click();
  await fresh.getByText(/^Online ·/).waitFor();
  assert.ok(await submit.isEnabled());
  assert.equal(tries, 2);
  assert.equal(await fresh.locator(".lucide-lock-open").count(), 1);
  assert.ok(await fresh.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  await fresh.close();
  // A saved transport cannot influence a probe that requires certificate validation.
  const strict = await browser.newPage({ locale: "en-US", reducedMotion: "reduce" });
  const strictOrigin = "https://strict.test";
  const oldTransport = "http://127.0.0.1:12345";
  await strict.addInitScript(({ origin, transport }) => {
    localStorage.setItem("xdesk_custom_server_url", origin);
    window.serverWrites = 0;
    window.__TAURI_INTERNALS__ = {
      async invoke(command) {
        if (command === "get_server_tls_state") return {
          server_url: origin, insecure_tls: true, proxy_base_url: transport,
        };
        if (command === "set_custom_server_url") window.serverWrites++;
        if (command === "test_insecure_server_health") {
          if (window.invalidResponse) throw "invalid_health_response";
          return new Promise(resolve => { window.resolveNativeProbe = resolve; });
        }
        return null;
      },
    };
  }, { origin: strictOrigin, transport: oldTransport });
  const attempted = [];
  await strict.route("**/*", async route => {
    const { origin, pathname } = new URL(route.request().url());
    if (pathname === "/api/health") {
      attempted.push(origin);
      if (origin === strictOrigin) return route.abort("failed");
      return route.fulfill({ json: api[pathname] });
    }
    return route.fulfill({ path: join("../server/internal/webui/dist", pathname === "/" ? "index.html" : pathname) });
  });
  await strict.goto("http://localhost/");
  await strict.getByText(/^Online ·/).waitFor();
  await strict.getByRole("button", { name: "Custom server address" }).click();
  const certificateOption = strict.getByRole("switch", { name: "Skip HTTPS certificate verification" });
  assert.equal(await certificateOption.getAttribute("aria-checked"), "true");
  await certificateOption.click();
  attempted.length = 0;
  await strict.getByRole("button", { name: "Test and save" }).click();
  await strict.getByRole("alert").filter({ hasText: /Check the address and network/ }).waitFor();
  assert.deepEqual(attempted, [strictOrigin]);
  assert.equal(await strict.evaluate(() => window.serverWrites), 0);
  await certificateOption.click();
  await strict.clock.install();
  await strict.getByRole("button", { name: "Test and save" }).click();
  await strict.waitForFunction(() => typeof window.resolveNativeProbe === "function");
  await strict.clock.fastForward(5100);
  await strict.getByRole("alert").filter({ hasText: /Could not reach XDesk/ }).waitFor();
  const serverInput = strict.locator('input[type="url"]');
  assert.ok(await serverInput.isEditable());
  await serverInput.fill("next.test");
  await strict.evaluate(info => window.resolveNativeProbe(info), api["/api/health"]);
  assert.equal(await serverInput.inputValue(), "next.test");
  assert.equal(await certificateOption.getAttribute("aria-checked"), "false");
  await strict.evaluate(() => window.invalidResponse = true);
  await certificateOption.click();
  await strict.getByRole("button", { name: "Test and save" }).click();
  await strict.getByRole("alert").filter({ hasText: /valid XDesk response/ }).waitFor();
  assert.equal(await strict.evaluate(() => window.serverWrites), 0);
  await strict.close();

  console.log("Startup, host rollback, lazy navigation and server change passed.");
} finally {
  await browser.close();
}
