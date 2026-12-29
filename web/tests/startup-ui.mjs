// Exercise the built app with a local, deterministic server and a desktop IPC fixture.
import { installerInventory } from "./installer-fixture.mjs";
import assert from "node:assert/strict";
import { sealAccountKey } from "./account-fixture.mjs";
import { launchBrowser } from "./ui-fixture.mjs";
import { join } from "node:path";
import { APP_VERSION, DEFAULT_SERVER_URL } from "../src/lib/product.ts";
import { DEFAULT_HOST_CONFIG } from "../src/lib/prefs.ts";

const dist = process.env.XDESK_TEST_WEB_DIST ?? "../server/internal/webui/dist";
const savedHost = { ...DEFAULT_HOST_CONFIG, desktop_role: "both", allow_remote_control: true, account_access_scope: JSON.stringify([DEFAULT_SERVER_URL, "1"]) };
const browser = await launchBrowser();
try {
  const page = await browser.newPage({ locale: "en-US", reducedMotion: "reduce" });
  page.setDefaultTimeout(4000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.addInitScript(defaults => {
    AbortSignal.timeout = undefined;
    localStorage.setItem("xdesk_auth_token", "fixture");
    window.__XDESK_NATIVE_BUILD_ID__ = "52528238397-4";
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
  }, savedHost);

  const api = {
    "/api/health": { status: "ok", initialized: true, registration_open: true, version: APP_VERSION },
    "/api/auth/me": { user: { id: "1", username: "demo" } },
    "/api/auth/sessions": { sessions: [] },
    "/api/installers": installerInventory(APP_VERSION),
    "/api/devices": { devices: [] },
    "/api/devices/local/host-credential": { token: "xdh1.local.fixture" },
    "/api/devices/win-local/host-credential": { token: "xdh1.windows.fixture" },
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
    return route.fulfill({ path: join(dist, pathname === "/" ? "index.html" : pathname) });
  });
  await page.goto("http://localhost/");
  const nav = page.locator("nav");
  // A valid session can start the desktop host while health is still pending.
  await page.waitForFunction(() => window.calls.includes("start_host_agent"));
  releaseHealth();
  await page.getByRole("button", { name: /About XDesk/ }).first().click();
  await page.locator("#about-xdesk:focus").waitFor();
  const nativeBuild = page.getByText("52528238397-4", { exact: true });
  assert.equal(await nativeBuild.isVisible(), false);
  await page.getByText("Build details", { exact: true }).click();
  await nativeBuild.waitFor();
  await page.evaluate(() => Object.defineProperty(navigator, "clipboard", {
    configurable: true, value: { writeText: async text => { window.report = JSON.parse(text); } },
  }));
  await page.getByRole("button", { name: "Copy diagnostics", exact: true }).click();
  assert.match(await page.evaluate(() => window.report.build.client), /52528238397-4/);
  await page.evaluate(() => { delete navigator.clipboard; });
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
  assert.equal(await control.getAttribute("aria-checked"), "true");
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
  await Promise.all([page.waitForRequest("https://slow.test/api/health"), draft.press("Enter")]);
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

  const firstRun = await browser.newPage({ locale: "en-US" });
  const fingerprint = "A1".repeat(32);
  await firstRun.addInitScript(({ defaults, fingerprint }) => {
    window.__TAURI_INTERNALS__ = {
      async invoke(command, args) {
        if (command === "get_host_config") return defaults;
        if (command === "diagnose_https_certificate" && args.url === "https://self-signed.test") return fingerprint;
        if (command === "test_pinned_server_health") {
          window.pinnedProbe = args;
          return { status: "ok", initialized: true, registration_open: true, version: "1.0" };
        }
        if (command === "set_custom_server_url") {
          if (window.cancelApproval) throw "permission_denied";
          window.savedAddress = args;
          return {server_url: args.url, certificate_sha256: args.certificateSha256, proxy_base_url: "http://127.0.0.1:1/_xdesk_tls/test"};
        }
        return null;
      },
    };
  }, { defaults: DEFAULT_HOST_CONFIG, fingerprint });
  await firstRun.route("**/*", route => {
    const { origin, pathname } = new URL(route.request().url());
    if (pathname === "/api/health" && origin === "https://ready.test") {
      return route.fulfill({ json: api[pathname] });
    }
    if (pathname.startsWith("/api/") || origin !== "http://localhost") return route.abort();
    return route.fulfill({ path: join(dist, pathname === "/" ? "index.html" : pathname) });
  });
  await firstRun.goto("http://localhost/");
  const firstAddress = firstRun.locator('input[type="url"]');
  await firstAddress.waitFor();
  await firstAddress.fill("http://office.test:8080");
  assert.equal(await firstRun.getByText("Offline", { exact: true }).count(), 0);
  await firstRun.getByText("Unencrypted connection", { exact: true }).waitFor();
  await firstAddress.fill("self-signed.test");
  assert.equal(await firstRun.getByText("Unencrypted connection", { exact: true }).count(), 0);
  await firstAddress.press("Enter");
  await firstRun.getByRole("alert").filter({ hasText: fingerprint }).waitFor();
  assert.equal(await firstRun.evaluate(() => localStorage.getItem("xdesk_custom_server_url")), null);
  const trust = firstRun.getByRole("switch", { name: "I verified the fingerprint and trust this certificate" });
  assert.equal(await trust.getAttribute("aria-checked"), "false");
  assert.equal(await firstRun.evaluate(() => window.pinnedProbe), undefined);
  await firstRun.evaluate(() => window.cancelApproval = true);
  await trust.click();
  await firstRun.getByRole("button", { name: "Test and save" }).click();
  await firstRun.getByText("Cancelled. Your server settings are unchanged.").waitFor();
  assert.equal(await firstRun.evaluate(() => localStorage.getItem("xdesk_custom_server_url")), null);
  assert.equal(await firstRun.evaluate(() => window.savedAddress), undefined);
  await firstRun.evaluate(() => window.cancelApproval = false);
  await firstAddress.press("Enter");
  assert.equal(await trust.getAttribute("aria-checked"), "false");
  await trust.click();
  await firstRun.getByRole("button", { name: "Test and save" }).click();
  await firstAddress.waitFor({ state: "detached" });
  const savedPin = firstRun.getByText("Server certificate pinned", { exact: true });
  await savedPin.waitFor();
  assert.equal(await firstRun.locator("code").filter({ hasText: fingerprint }).isVisible(), false);
  await savedPin.click();
  await firstRun.locator("code").filter({ hasText: fingerprint }).waitFor();
  for (const args of await firstRun.evaluate(() => [window.pinnedProbe, window.savedAddress])) {
    assert.deepEqual(args, {url:"https://self-signed.test", certificateSha256:fingerprint});
  }
  await firstRun.getByRole("button", { name: "Custom server address" }).click();
  await savedPin.waitFor();
  assert.equal(await firstRun.locator("code").filter({ hasText: fingerprint }).isVisible(), false);
  await firstAddress.fill("ready.test");
  assert.equal(await savedPin.count(), 0);
  await firstAddress.press("Enter");
  await firstAddress.waitFor({ state: "detached" });
  assert.equal(await firstRun.evaluate(() => localStorage.getItem("xdesk_custom_server_url")), "https://ready.test");
  await firstRun.close();

  for (const origin of ["http://localhost", "https://desk.test:8443"]) {
    const setup = await browser.newPage({ locale: "en-US" });
    setup.setDefaultTimeout(5000);
    await setup.addInitScript(() => {
      Object.defineProperty(navigator, "clipboard", { value: {
        writeText: async value => { window.copiedAddress = value; },
      } });
    });
    const setupWrites = [];
    await setup.route("**/*", route => {
      if (route.request().method() === "PATCH") setupWrites.push(route.request().postDataJSON());
      const { pathname } = new URL(route.request().url());
      if (pathname === "/api/health") return route.fulfill({ json: { status: "ok", version: APP_VERSION, registration_open: false } });
      if (pathname === "/api/auth/register") {
        assert.equal(route.request().postDataJSON().setup_token, "private-setup-fixture");
        return route.fulfill({ json: {
          user: { id: "1", username: "demo", is_admin: true }, token: "fixture", session_id: "setup",
        } });
      }
      if (pathname.startsWith("/api/")) return route.fulfill({ json: api[pathname] ?? {} });
      return route.fulfill({ path: join(dist, pathname === "/" ? "index.html" : pathname) });
    });
    await setup.goto(origin);
    await setup.getByRole("button", { name: "Set up first administrator" }).click();
    await setup.getByLabel("Setup token").fill("private-setup-fixture");
    await setup.locator('input[autocomplete="username"]').fill("demo");
    await setup.locator('input[autocomplete="new-password"]').fill("test-only-password");
    await setup.getByRole("button", { name: "Create admin and continue" }).click();
    const address = setup.getByRole("textbox", { name: "Server address for other devices" });
    const copy = setup.getByRole("button", { name: "Copy server address", exact: true });
    await address.waitFor();
    const advanced = setup.locator("details").filter({ hasText: "Advanced settings" });
    assert.ok(!await advanced.evaluate(el => el.open));
    await advanced.locator("summary").click();
    assert.ok(await advanced.evaluate(el => el.open));
    await advanced.locator("summary").click();
    const local = origin === "http://localhost";
    assert.equal(await address.inputValue(), local ? "" : origin);
    if (local) {
      await address.fill("https://127.0.0.1:8080");
      assert.ok(await copy.isDisabled());
      await address.fill("https://192.168.1.10:8080");
    }
    await copy.click();
    assert.equal(await setup.evaluate(() => window.copiedAddress), local ? "https://192.168.1.10:8080" : origin);
    await setup.getByRole("button", { name: local ? "Skip" : "Finish setup and continue", exact: true }).click();
    await setup.getByRole("button", { name: "Install XDesk on another computer" }).click();
    assert.deepEqual(setupWrites, []);
    await setup.getByRole("img", { name: "Installation QR code" }).waitFor();
    await setup.getByRole("button", { name: "Copy installation link" }).click();
    const shared = local ? "https://192.168.1.10:8080" : origin;
    assert.equal(await setup.evaluate(() => window.copiedAddress), shared + "/#install");
    await setup.evaluate(() => { window.open = url => window.installLink = url; });
    await setup.getByText("Choose a desktop download", { exact: true }).click();
    await setup.getByText("Choose another system", { exact: true }).click();
    for (const os of ["Windows", "macOS", "Linux"]) {
      await setup.getByRole("button", { name: new RegExp("^(Download for )?" + os + " ") }).click();
      assert.equal(await setup.evaluate(() => window.installLink), shared + "/api/installers/" + APP_VERSION + "/" + installerInventory(APP_VERSION).installers.find(a => a.os === os).name);
    }
    await setup.keyboard.press("Escape");
    await setup.getByText("Need help connecting?", { exact: true }).click();
    assert.equal(await address.inputValue(), shared);
    await copy.click();
    assert.equal(await setup.evaluate(() => window.copiedAddress), shared);
    await setup.getByText("How do I control both computers?", { exact: true }).click();
    await setup.getByText(/Select Both during setup/).waitFor();
    await setup.close();
  }

  for (const [role, initialConfig] of [
    ["controller", DEFAULT_HOST_CONFIG], ["host", DEFAULT_HOST_CONFIG], ["both", DEFAULT_HOST_CONFIG],
    ["controller", { ...DEFAULT_HOST_CONFIG, desktop_role: null, allow_remote_control: true }],
    ["host", { ...DEFAULT_HOST_CONFIG, desktop_role: "both", allow_remote_control: true }],
  ]) {
    const fresh = await browser.newPage({ locale: "en-US", reducedMotion: "reduce" });
    fresh.setDefaultTimeout(5000);
    await fresh.addInitScript(config => {
      localStorage.setItem("xdesk_auth_token", "fixture");
      window.starts = 0;
      window.__TAURI_INTERNALS__ = { async invoke(command, args) {
        if (command === "get_host_config") return JSON.parse(localStorage.getItem("savedRole")) ?? config;
        if (command === "update_host_config") {
          if (window.deny) throw new Error("permission_denied");
          localStorage.setItem("savedRole", JSON.stringify(args.config));
        }
        if (command === "local_device_identity") return { id: "local", credential: "fixture" };
        if (command === "start_host_agent") { window.starts++; return true; }
        if (command === "port_forward_request") return [];
        return null;
      } };
    }, initialConfig);
    const registrations = [];
    let credentials = 0;
    await fresh.route("**/*", route => {
      const req = route.request();
      const { pathname } = new URL(req.url());
      if (pathname === "/api/devices/register") {
        registrations.push(req.postDataJSON());
        return route.fulfill({ json: { device: { id: "local", allow_remote_control: role !== "controller" } } });
      }
      if (pathname.endsWith("/host-credential")) credentials++;
      if (pathname.startsWith("/api/")) return route.fulfill({ json: api[pathname] ?? {} });
      return route.fulfill({ path: join(dist, pathname === "/" ? "index.html" : pathname) });
    });
    await fresh.goto("http://localhost/");
    const confirm = fresh.getByRole("button", { name: "Confirm", exact: true });
    assert.ok(await confirm.isDisabled());
    await fresh.locator('input[value="' + role + '"]').check();
    if (role === "both") {
      await fresh.evaluate(() => window.deny = true);
      await confirm.click();
      await fresh.getByRole("alert").waitFor();
      await fresh.evaluate(() => window.deny = false);
    }
    assert.equal(registrations.length, 0);
    assert.equal(credentials, 0);
    for (const initial of [true, false]) {
      const registered = fresh.waitForResponse(r => r.url().endsWith("/api/devices/register"));
      if (initial) await confirm.click();
      else await fresh.reload();
      await registered;
      assert.equal(registrations.at(-1).allow_remote_control, role === "controller" ? false : undefined);
      assert.equal(await fresh.evaluate(() => JSON.parse(localStorage.getItem("savedRole")).desktop_role), role);
      assert.equal(await fresh.evaluate(() => JSON.parse(localStorage.getItem("savedRole")).account_access_scope),
        role === "controller" ? null : JSON.stringify([DEFAULT_SERVER_URL, "1"]));
      if (role !== "controller") await fresh.waitForFunction(() => window.starts === 1);
      else assert.equal(credentials, 0);
    }
    if (role === "both") {
      const count = registrations.length;
      await fresh.evaluate(() => {
        const config = JSON.parse(localStorage.getItem("savedRole"));
        config.account_access_scope = JSON.stringify(["https://previous.test", "other"]);
        config.allow_terminal = true;
        config.disable_files = false;
        config.port_forward.enabled = true;
        config.launchers = [{ kind: "app", name: "test", target: "fixture" }];
        localStorage.setItem("savedRole", JSON.stringify(config));
      });
      await fresh.reload();
      await fresh.getByText(/The account or server changed/).waitFor();
      assert.equal(registrations.length, count);
      assert.equal(await fresh.evaluate(() => window.starts), 0);
      await fresh.locator('input[value="both"]').check();
      await confirm.click();
      await fresh.waitForFunction(() => window.starts === 1);
      const changed = await fresh.evaluate(() => JSON.parse(localStorage.getItem("savedRole")));
      assert.equal(changed.account_access_scope, JSON.stringify([DEFAULT_SERVER_URL, "1"]));
      assert.equal(changed.port_forward.enabled, false);
      assert.equal(changed.allow_terminal, false);
      assert.equal(changed.disable_files, true);
      assert.deepEqual(changed.launchers, []);
      await fresh.locator("nav").getByRole("button", { name: "Host settings" }).click();
      const writes = [];
      await fresh.route("**/api/devices/local", route => {
        if (route.request().method() === "PATCH") writes.push(route.request().postDataJSON());
        return route.fulfill({ json: {} });
      });
      const toggle = fresh.getByRole("switch", { name: "Allow remote control from this account" });
      assert.equal(await toggle.getAttribute("aria-checked"), "true");
      assert.equal(await fresh.getByRole("switch", { name: "Same-account access" }).count(), 0);
      await fresh.route("**/api/devices/local/host-credential", route =>
        route.fulfill({ status: 403, json: { error: "host_remote_control_disabled" } }));
      await fresh.getByRole("switch", { name: "Show remote session badge" }).click();
      await toggle.and(fresh.locator('[aria-checked="false"]')).waitFor();
      assert.deepEqual(writes, [], "an unrelated setting must not re-enable a revoked device");
    }
    await fresh.close();
  }

  // A Windows service can be running while its worker is offline. Exercise both
  // session restoration and interactive login through the real desktop shell.
  for (const scenario of ["restore", "online", "upgrade", "login", "recover", "saved-off", "revoked"]) {
    const win = await browser.newPage({ locale: "en-US", reducedMotion: "reduce", userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64)" });
    win.setDefaultTimeout(4000);
    const winErrors = [];
    win.on("pageerror", error => winErrors.push(error.message));
    await win.addInitScript(({ defaults, restore }) => {
      if (restore) localStorage.setItem("xdesk_auth_token", "restored-token");
      const service = { supported: true, installed: true, running: true };
      window.starts = [];
      window.installs = [];
      window.viewerRequests = [];
      window.__TAURI_INTERNALS__ = {
        async invoke(command, args) {
          if (command === "controller_pairing" && args.deviceId === "win-remote") return "xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8";
          if (command === "open_native_viewer") {
            window.viewerRequests.push(args.request);
            return true;
          }
          if (command === "get_host_config") return defaults;
          if (command === "update_host_config") {
            if (window.denyGrant) throw new Error("permission_denied");
            defaults = args.config;
          }
          if (command === "get_windows_service_status") return service;
          if (command === "local_device_identity") return { id: "win-local", credential: "fixture" };
          if (command === "get_device_info") return { hostname: "Workstation", os: "windows", arch: "x64" };
          if (command === "port_forward_request") return [];
          if (command === "host_session_count") return 0;
          if (command === "start_host_agent") {
            window.starts.push(args);
            if (args.serviceSync === "restore") throw new Error("Service needs repair");
            return true;
          }
          if (command === "install_windows_service") {
            window.installs.push(args);
            window.appliedTerminal = defaults.allow_terminal;
            return service;
          }
          return null;
        },
      };
    }, {
      defaults: scenario === "upgrade" ? { ...savedHost, account_access_scope: null }
        : scenario === "saved-off" ? { ...savedHost, allow_remote_control: false } : savedHost,
      restore: scenario !== "login",
    });
    const paused = scenario === "saved-off" || scenario === "revoked";
    const device = { id: "win-local", name: "Workstation", os: "windows", codecs: "", online: scenario === "online" || scenario === "upgrade", allow_remote_control: !paused };
    const devices = device.online ? [device, { ...device, id: "win-remote", name: "Remote PC" }] : [device];
    const registrations = [];
    let credentialRequests = 0;
    await win.route("**/*", route => {
      const req = route.request();
      const { pathname } = new URL(req.url());
      if (pathname === "/api/auth/login") return route.fulfill({ json: { ...api["/api/auth/me"], token: "fresh-token", session_id: "login" } });
      if (pathname === "/api/devices/register") {
        registrations.push(req.postDataJSON());
        return route.fulfill({ json: { device } });
      }
      if (pathname === "/api/devices") return route.fulfill({ json: { devices } });
      if (pathname === "/api/devices/win-remote/account-pairing") return route.fulfill({ json: sealAccountKey(req.postDataJSON().public_key, "win-remote") });
      if (pathname === "/api/devices/win-local/host-credential") credentialRequests++;
      if (pathname.startsWith("/api/")) return route.fulfill({ json: api[pathname] ?? {} });
      return route.fulfill({ path: join(dist, pathname === "/" ? "index.html" : pathname) });
    });
    const registration = win.waitForResponse(r => r.url().endsWith("/api/devices/register"));
    await win.goto("http://localhost/");
    if (scenario === "login") {
      await win.getByText(/Remote control is enabled on this computer/).waitFor();
      await win.locator('input[autocomplete="username"]').fill("demo");
      await win.locator('input[type="password"]').fill("local-example");
      await win.getByRole("button", { name: "Sign in", exact: true }).click();
    }
    if (scenario === "upgrade") {
      // An old Windows service may appear online until the last heartbeat expires.
      await win.locator('input[value="both"]').check();
      assert.equal(registrations.length, 0);
      assert.equal(credentialRequests, 0);
      assert.deepEqual(await win.evaluate(() => window.starts), []);
      await win.getByRole("button", { name: "Confirm", exact: true }).click();
    }
    await registration;
    assert.equal(registrations[0].allow_remote_control, scenario === "saved-off" ? false : undefined);
    if (paused) {
      await win.locator("nav").getByRole("button", { name: "Host settings" }).click();
      await win.getByText("Incoming connections paused", { exact: true }).waitFor();
      const toggle = win.getByRole("switch", { name: "Allow remote control from this account" });
      assert.equal(await toggle.getAttribute("aria-checked"), "false");
      assert.equal(credentialRequests, 0);
      assert.deepEqual(await win.evaluate(() => window.starts), []);
      assert.deepEqual(winErrors, []);
      await win.close();
      continue;
    }
    await win.waitForFunction(() => window.starts.length > 0);
    const session = { serverUrl: DEFAULT_SERVER_URL, deviceId: device.id, token: "xdh1.windows.fixture" };
    const expected = { ...session, deviceName: device.name, serviceSync: scenario === "online" ? undefined : scenario === "login" ? "login" : "restore" };
    assert.deepEqual(await win.evaluate(() => window.starts), [expected]);
    if (scenario === "online") {
      // Exercise the real settings-to-viewer IPC payload on Windows.
      const nav = win.locator("nav");
      const hdr = win.getByRole("switch", { name: /HDR10/ });
      for (const [codec, hdr10] of [["auto", true], ["av1", false], ["h265", true]]) {
        await nav.getByRole("button", { name: "Streaming & input" }).click();
        await win.locator("summary").filter({hasText: "Advanced video settings"}).click();
        if (codec === "auto") await hdr.click();
        else await win.getByRole("radio", { name: codec === "av1" ? "AV1" : "H.265" }).click();
        assert.equal(await hdr.getAttribute("aria-checked"), String(hdr10));
        await nav.getByRole("button", { name: "My devices" }).click();
        await win.getByRole("button", { name: "Connect · Remote PC" }).click();
        await win.waitForFunction(() => window.viewerRequests.length > 0);
        const request = await win.evaluate(() => window.viewerRequests.shift());
        assert.equal(request.deviceId, "win-remote");
        assert.equal(request.codec, codec);
        assert.equal(request.hdr10, hdr10);
      }
    }
    await win.locator("nav").getByRole("button", { name: "Host settings" }).click();
    await win.getByText("Service running", { exact: true }).waitFor();
    await win.getByText(device.online ? "Host online" : "Host offline", { exact: true }).waitFor();
    if (scenario === "recover") {
      const warning = win.getByText(/The host service could not sync/);
      await warning.waitFor();
      device.online = true;
      await win.evaluate(() => window.dispatchEvent(new Event("focus")));
      await win.getByText("Host online", { exact: true }).waitFor();
      await warning.waitFor({ state: "hidden" });
      assert.deepEqual(await win.evaluate(() => window.starts), [expected]);
      assert.deepEqual(await win.evaluate(() => window.installs), []);
    } else if (scenario === "restore") {
      await win.getByText(/The host service could not sync/).waitFor();
      const repair = win.getByRole("button", { name: "Repair service", exact: true });
      const dialog = win.getByRole("dialog", { name: "Repair service" });
      await repair.click();
      await dialog.getByRole("button", { name: "Cancel" }).click();
      await dialog.waitFor({ state: "hidden" });
      assert.equal(registrations.length, 1);
      assert.deepEqual(await win.evaluate(() => window.installs), []);
      // A different device in the registration response must never be bound.
      await win.route("**/api/devices/register", route => route.fulfill({
        json: { device: { ...device, id: "other-device" } },
      }), { times: 1 });
      await repair.click();
      await dialog.getByRole("button", { name: "Repair and restart" }).click();
      await win.getByText(/Sign in again and allow remote control/).waitFor();
      assert.deepEqual(await win.evaluate(() => window.installs), []);
      await repair.click();
      await dialog.getByRole("button", { name: "Repair and restart" }).click();
      await win.getByText("Settings applied and service restarted").waitFor();
      assert.deepEqual(registrations.map(r => r.id), [device.id, device.id]);
      assert.deepEqual(await win.evaluate(() => window.installs.map(i => i.session)), [session]);
      assert.deepEqual(await win.evaluate(() => window.starts.map(s => s.serviceSync)), ["restore", undefined]);
      // The SCM success alone cannot mark a host online.
      await win.getByText("Host offline", { exact: true }).waitFor();
      const apply = win.getByRole("button", { name: "Apply and restart service", exact: true });
      const confirm = win.getByRole("dialog").getByRole("button", { name: "Apply and restart", exact: true });
      await win.getByRole("switch", { name: "Allow remote terminal" }).click();
      await win.evaluate(() => { window.denyGrant = true; });
      await apply.click();
      await confirm.click();
      await win.getByText(/Save failed/).first().waitFor();
      assert.equal(await win.evaluate(() => window.installs.length), 1);
      await win.evaluate(() => { window.denyGrant = false; });
      await apply.click();
      await confirm.click();
      await win.waitForFunction(() => window.installs.length === 2);
      assert.equal(await win.evaluate(() => window.appliedTerminal), true);
      assert.equal(await win.evaluate(() => "config" in window.installs.at(-1)), false);
    } else {
      const toggle = win.getByRole("switch", { name: "Allow remote control from this account" });
      for (const allowed of [false, true]) {
        const request = win.waitForRequest(r => r.method() === "PATCH" && r.url().endsWith("/api/devices/win-local"));
        await toggle.click();
        assert.equal((await request).postDataJSON().allow_remote_control, allowed);
      }
      await win.waitForFunction(() => window.starts.length === 2);
      assert.deepEqual(await win.evaluate(() => window.starts.map(s => s.serviceSync)), [expected.serviceSync, "restore"]);
      assert.deepEqual(await win.evaluate(() => window.installs), []);
    }
    assert.deepEqual(winErrors, []);
    await win.close();
  }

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
    return route.fulfill({ path: join(dist, pathname === "/" ? "index.html" : pathname) });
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
  // Never downgrade a previously pinned origin, even if system trust would succeed.
  const strict = await browser.newPage({ locale: "en-US", reducedMotion: "reduce", viewport: { width: 350, height: 730 } });
  strict.setDefaultTimeout(5000);
  const strictOrigin = "https://strict.test";
  const proxyPath = "/_xdesk_tls/fixture";
  const oldTransport = `http://127.0.0.1:12345${proxyPath}`;
  await strict.addInitScript(({ origin, transport }) => {
    localStorage.setItem("xdesk_custom_server_url", origin);
    window.serverWrites = 0;
    Object.defineProperty(navigator, "clipboard", { value: {
      writeText: async value => { window.copiedFingerprint = value; },
    } });
    window.__TAURI_INTERNALS__ = {
      async invoke(command) {
        if (command === "get_server_tls_state") return {
          server_url: origin, certificate_sha256: "AB".repeat(32), proxy_base_url: transport,
        };
        if (command === "set_custom_server_url") window.serverWrites++;
        if (command === "diagnose_https_certificate") return (window.sameLeaf ? "ab" : "CC").repeat(32);
        if (command === "test_pinned_server_health") {
          if (!window.allowTest) throw "connection_failed";
          if (window.invalidResponse) throw "invalid_health_response";
          return new Promise(resolve => { window.resolveNativeProbe = resolve; });
        }
        return null;
      },
    };
  }, { origin: strictOrigin, transport: oldTransport });
  const attempted = [];
  let reachedBridge = false;
  let unavailable = true;
  await strict.route("**/*", async route => {
    const { origin, pathname } = new URL(route.request().url());
    if (origin === new URL(oldTransport).origin && pathname === `${proxyPath}/api/health`) {
      reachedBridge = true;
      if (unavailable) return route.abort();
      return route.fulfill({ json: api["/api/health"] });
    }
    if (pathname === "/api/health") {
      attempted.push(origin);
      return route.fulfill({ json: api[pathname] });
    }
    return route.fulfill({ path: join(dist, pathname === "/" ? "index.html" : pathname) });
  });
  await strict.goto("http://localhost/");
  const savedRow = strict.getByText("Server certificate pinned", { exact: true });
  const savedValue = strict.locator("code").filter({ hasText: "AB".repeat(32) });
  const retryBridge = strict.getByRole("button", { name: "Retry connection" });
  await retryBridge.waitFor();
  await savedRow.waitFor();
  assert.ok(await savedValue.isHidden());
  await savedRow.click();
  await savedValue.waitFor();
  await savedRow.click();
  unavailable = false;
  await retryBridge.click();
  await strict.getByText(/^Online ·/).waitFor();
  assert.equal(reachedBridge, true);
  await strict.getByRole("button", { name: "Custom server address" }).click();
  const serverInput = strict.locator('input[type="url"]');
  await savedRow.waitFor();
  assert.ok(await savedValue.isHidden());
  await savedRow.click();
  await savedValue.waitFor();
  await strict.getByRole("button", { name: "Copy Saved fingerprint · SHA-256" }).click();
  assert.equal(await strict.evaluate(() => window.copiedFingerprint), "AB".repeat(32));
  for (const other of ["http://strict.test", "strict.test:8443", "different.test", ""]) {
    await serverInput.fill(other);
    assert.equal(await savedRow.count(), 0);
    assert.equal(await savedValue.count(), 0);
    await serverInput.fill("STRICT.test:443/path");
    await savedRow.waitFor();
    assert.ok(await savedValue.isHidden());
  }
  await serverInput.press("Escape");
  await savedRow.waitFor();
  assert.ok(await savedValue.isHidden());
  await strict.getByRole("button", { name: "Custom server address" }).click();
  const certificateOption = strict.getByRole("switch", { name: "I verified the fingerprint and trust this certificate" });
  assert.equal(await certificateOption.count(), 0);
  attempted.length = 0;
  await strict.evaluate(() => window.sameLeaf = true);
  await strict.getByRole("button", { name: "Test and save" }).click();
  await strict.getByRole("alert").filter({ hasText: /Could not reach XDesk/ }).waitFor();
  await strict.evaluate(() => window.sameLeaf = false);
  await strict.getByRole("button", { name: "Test and save" }).click();
  const changedAlert = strict.getByRole("alert").filter({ hasText: /certificate has changed/ });
  await changedAlert.waitFor();
  assert.ok((await changedAlert.textContent()).includes("CC".repeat(32)));
  await changedAlert.getByText("New fingerprint from server · SHA-256").waitFor();
  assert.ok(await savedValue.isHidden());
  await savedRow.click();
  await savedValue.waitFor();
  assert.ok(await strict.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  assert.equal(await certificateOption.count(), 0);
  assert.deepEqual(attempted, []);
  assert.equal(await strict.evaluate(() => window.serverWrites), 0);
  await strict.evaluate(() => window.allowTest = true);
  await strict.clock.install();
  await strict.getByRole("button", { name: "Test and save" }).click();
  await strict.waitForFunction(() => typeof window.resolveNativeProbe === "function");
  await strict.clock.fastForward(5100);
  await strict.getByRole("alert").filter({ hasText: /Connection timed out/ }).waitFor();
  assert.ok(await serverInput.isEditable());
  await serverInput.fill("next.test");
  await strict.evaluate(info => window.resolveNativeProbe(info), api["/api/health"]);
  assert.equal(await serverInput.inputValue(), "next.test");
  assert.equal(await certificateOption.count(), 0);
  await strict.evaluate(() => window.invalidResponse = true);
  await serverInput.fill(strictOrigin);
  await strict.getByRole("button", { name: "Test and save" }).click();
  await strict.getByRole("alert").filter({ hasText: /valid XDesk response/ }).waitFor();
  assert.equal(await strict.evaluate(() => window.serverWrites), 0);
  await strict.close();

  const privatePage = await browser.newPage({ locale: "en-US" });
  privatePage.setDefaultTimeout(5000);
  const privateErrors = [];
  privatePage.on("pageerror", error => privateErrors.push(error.message));
  await privatePage.addInitScript(() => {
    for (const key of ["localStorage", "sessionStorage"]) {
      Object.defineProperty(window, key, {
        get() { throw new DOMException("Storage blocked", "SecurityError"); },
      });
    }
  });
  await privatePage.route("**/*", async route => {
    const { origin, pathname, searchParams } = new URL(route.request().url());
    if (origin !== "http://localhost") return route.abort();
    if (pathname === "/api/auth/login") return route.fulfill({ json: {
      token: "memory-token", session_id: "memory-session", user: api["/api/auth/me"].user,
    } });
    if (pathname === "/api/devices") return route.fulfill({ json: { devices: [{
      id: "work", name: "Work", os: "darwin", group_name: "ALL", online: true,
      allow_remote_control: true, privacy_active: false, codecs: "h264", resolution: "1920x1080", version: APP_VERSION,
    }] } });
    if (pathname === "/api/devices/work/preview") {
      return route.fulfill(searchParams.has("refresh") ? { status: 401, json: {} } : { status: 204 });
    }
    if (pathname.startsWith("/api/")) return route.fulfill({ json: api[pathname] ?? {} });
    return route.fulfill({ path: join(dist, pathname === "/" ? "index.html" : pathname) });
  });
  await privatePage.goto("http://localhost/");
  await privatePage.getByLabel("Username", { exact: true }).fill("demo");
  await privatePage.getByLabel("Password", { exact: true }).fill("fixture-password");
  const privateDevices = privatePage.waitForRequest("**/api/devices", { timeout: 5000 });
  await privatePage.getByRole("button", { name: "Sign in", exact: true }).click();
  assert.equal((await privateDevices).headers().authorization, "Bearer memory-token");
  await privatePage.locator("nav").waitFor();
  await privatePage.getByRole("button", { name: "Refresh preview" }).click();
  await privatePage.getByRole("button", { name: "Sign in", exact: true }).waitFor();
  assert.deepEqual(privateErrors, []);
  await privatePage.close();

  console.log("First connection, setup address sharing, certificate diagnostics, Windows host startup and server changes passed.");
} finally {
  await browser.close();
}
