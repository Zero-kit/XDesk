// Browser regression against the production build with local fixtures only.
import assert from "node:assert/strict";
import { launchBrowser } from "./ui-fixture.mjs";
import { join } from "node:path";
import { APP_VERSION } from "../src/lib/product.ts";

const browser = await launchBrowser();
try {
  const page = await browser.newPage({ locale: "en-US", reducedMotion: "reduce" });
  const violations = [];
  page.on("console", msg => { if (/Content Security Policy/i.test(msg.text())) violations.push(msg.text()); });
  let catalogRequests = 0;
  let inspected = 0;
  let failInspection = false;
  const stable = "v0.6.4";
  const migrated = new Set();
  const writes = [];
  const user = { id: "1", username: "demo", is_admin: false };
  const settingsRequests = [];
  const routes = {
    "/api/health": { status: "ok", initialized: true, registration_open: true, version: APP_VERSION },
    "/api/auth/me": { user },
    "/api/auth/sessions": { current_session_id: "session", sessions: [] },
    "/api/devices": { devices: [] },
    "/api/account/update-channel": { account_update_channel: "stable", devices: [] },
    "/api/admin/settings": {
      total_users: 1, online_hosts: 0, online_controllers: 1, registration_open: false, embedded_turn_enabled: false,
      stun_url: "", turn_url: "", turn_user: "", turn_pass: "", effective_turn_url: "", effective_stun_url: "",
    },
    "/api/admin/test-relay": { stun_ok: false, turn_ok: true, turn_rtt_ms: 17 },
    "/api/admin/users": { users: [user] },
  };
  await page.route("**/*", route => {
    const { origin, pathname } = new URL(route.request().url());
    if (origin !== "http://localhost") return route.abort();
    if (pathname.startsWith("/api/devices/") && route.request().method() !== "GET") writes.push(pathname);
    if (pathname === "/api/admin/upgrade-check") {
      assert.equal(route.request().headers().authorization, "Bearer local-fixture");
      const tag = new URL(route.request().url()).searchParams.get("target");
      assert.equal(tag, catalogRequests === 1 ? stable : catalogRequests === 2 ? "v99.0.0" : "v" + APP_VERSION);
      inspected++;
      if (failInspection) return route.fulfill({ status: 503, json: {} });
      const inWindow = tag !== "v99.0.0";
      const hosts = ["legacy","unknown_version","approval_required","offline","account_access_seen","account_access_seen"].map((status, i) => {
        const version = i === 0 ? "0.6.3" : i === 1 ? "" : migrated.has(i) ? stable.slice(1) : APP_VERSION;
        const outside = i >= 4 && (!inWindow || tag !== stable && migrated.has(i));
        const action = i <= 2 ? "local_required" : i === 3 || outside ? "review" : tag === "v" + version ? "current" : "candidate";
        return { name: "Office " + i, id: "host" + i, version, action, online: i >= 4, has_grant: i >= 3,
          status: outside ? "outside_window" : status, owner: i === 5 ? "other" : "demo", os: "macOS" };
      });
      return route.fulfill({ json: { target: tag, hosts, at_risk: hosts.filter(h => ["review", "local_required"].includes(h.action)).length,
        disabled: 1, minimum_host: "v0.6.4-dev.3", maximum_target: stable, target_in_window: inWindow } });
    }
    if (pathname === "/api/releases/stable") {
      assert.equal(route.request().headers().authorization, "Bearer local-fixture");
      catalogRequests++;
      const tag = catalogRequests === 1 ? stable : catalogRequests === 2 ? "v99.0.0" : "v0.0.1";
      const notes = "**Before upgrading** Save a backup.\n\n- Server release notes\n- Installer changes";
      return route.fulfill({ json: { schema: 1, releases: [{ tag_name: tag, notes }] } });
    }
    if (["/api/admin/settings", "/api/admin/users", "/api/auth/sessions"].includes(pathname)) settingsRequests.push(pathname);
    if (pathname === "/api/admin/settings" && route.request().method() === "PATCH") {
      const patch = route.request().postDataJSON();
      Object.assign(routes[pathname], patch, { effective_turn_url: patch.turn_url });
    }
    if (pathname.startsWith("/api/")) return route.fulfill({ json: routes[pathname] || {} });
    return route.fulfill({ headers: { "Content-Security-Policy": "connect-src 'self'" }, path: join(process.env.XDESK_TEST_WEB_DIST || "../server/internal/webui/dist", pathname === "/" ? "index.html" : pathname) });
  });
  await page.goto("http://localhost/");
  await page.evaluate(() => localStorage.setItem("xdesk_auth_token", "local-fixture"));
  const openAccount = async () => {
    await page.reload();
    await page.locator("nav").getByRole("button", { name: "Account & security", exact: true }).click();
    await page.getByRole("heading", { name: "About XDesk", exact: true }).waitFor();
  };
  await openAccount();
  assert.equal(await page.locator("details").filter({ hasText: "Server upgrade" }).count(), 0);

  user.is_admin = true;
  await openAccount();
  assert.deepEqual(settingsRequests, [], "Inactive tabs should not load private data");
  await page.getByRole("tab", { name: "Server configuration" }).click();
  const serverCard = page.locator("section").filter({ has: page.getByRole("heading", { name: "Server settings", exact: true }) });
  const upgrade = serverCard.locator("details").filter({ hasText: "Server upgrade" });
  await upgrade.waitFor();
  assert.equal(await upgrade.evaluate(el => el.open), false);
  await serverCard.getByRole("button", { name: "Advanced settings" }).click();
  const probe = serverCard.getByRole("button", { name: "Test connectivity" });
  const save = serverCard.getByRole("button", { name: "Save relay settings" });
  assert.equal(await probe.isDisabled(), true);
  assert.equal(await save.isDisabled(), true);
  assert.equal(await serverCard.getByText("Built-in relay disabled", { exact: true }).count(), 2);
  assert.equal(await serverCard.getByText("Use client connection address").count(), 0);
  await serverCard.getByLabel("External TURN address (optional)").fill("turns:relay.example.com:5349");
  await serverCard.getByLabel("External TURN username").fill("fixture");
  await serverCard.getByLabel("External TURN secret").fill("fixture-secret");
  assert.equal(await probe.isDisabled(), true);
  await save.click();
  await probe.click();
  await serverCard.getByText("Reachable · 17 ms").waitFor();
  await serverCard.getByLabel("External TURN username").fill("different");
  assert.equal(await serverCard.getByText("Reachable · 17 ms").count(), 0);
  assert.equal(await probe.isDisabled(), true);
  assert.equal(await page.locator("section").filter({ has: page.locator("#about-xdesk") }).getByText(/^Server upgrade/).count(), 0);
  await upgrade.locator("summary").click();
  const check = upgrade.getByRole("button", { name: "Check for server updates (stable)", exact: true });
  const copy = upgrade.getByRole("button", { name: "Copy Docker Compose upgrade command" });
  assert.equal(await copy.count(), 0);
  const inspect = upgrade.getByRole("button", { name: "Check hosts across all accounts" });
  await inspect.click();
  await upgrade.getByText("4 hosts may become unreachable").waitFor();
  await upgrade.getByText("At the target with observed access (2)").waitFor();
  assert.equal(await upgrade.getByRole("combobox").count(), 0);
  assert.equal(await copy.count(), 0);
  await check.click();
  const summary = upgrade.locator("section").filter({ has: page.getByRole("heading", { name: "What’s new" }) });
  await summary.getByText("Before upgrading", { exact: true }).waitFor();
  assert.deepEqual(await summary.getByRole("listitem").allTextContents(), ["Server release notes", "Installer changes"]);
  await upgrade.getByText("4 hosts may become unreachable").waitFor();
  for (const text of ["Old host.", "Version unknown.", "No device grant.", "Offline. Reconnect"]) {
    await upgrade.getByText(text).waitFor();
  }
  await upgrade.getByText("Approval required on the host (3)").waitFor();
  await upgrade.getByText("Verify before proceeding (1)").waitFor();
  assert.equal(await copy.count(), 0);
  await upgrade.getByRole("combobox", { name: "Choose a pilot host" }).click();
  await page.getByRole("option", {name:/Office 5/}).click();
  await upgrade.getByText("Batch 1 of 2 · other").waitFor();
  if (process.env.XDESK_UPGRADE_SCREENSHOT) {
    await page.setViewportSize({ width: 1180, height: 1320 });
    await upgrade.screenshot({ path: process.env.XDESK_UPGRADE_SCREENSHOT });
  }
  await page.evaluate(() => {
    Object.defineProperty(navigator, "clipboard", {
      configurable: true, value: { writeText: async () => { throw new Error("Clipboard unavailable"); } },
    });
    document.execCommand = command => {
      const input = document.querySelector("textarea[readonly]");
      if (command !== "copy" || !input || input.selectionEnd !== input.value.length) return false;
      document.body.dataset.copiedCommand = input.value;
      return true;
    };
  });
  const verify = upgrade.getByRole("button", {name:"Recheck versions and access"});
  const confirm = upgrade.getByRole("checkbox", {name:/I verified reconnection/});
  assert.ok(await verify.isDisabled());
  await upgrade.getByRole("button", {name:"Copy this batch"}).click();
  const batch = JSON.parse(await page.locator("body").getAttribute("data-copied-command"));
  assert.equal(batch.target, stable);
  assert.equal(batch.owner, "other");
  assert.deepEqual(batch.hosts.map(h => h.id), ["host5"]);
  await confirm.check();
  await verify.click();
  await upgrade.getByText(/Pause and verify these hosts.*host5/).waitFor();
  assert.equal(await copy.count(), 0);
  migrated.add(5);
  await confirm.check();
  await verify.click();
  await upgrade.getByText("Batch 2 of 2 · demo").waitFor();
  assert.ok(await verify.isDisabled());
  migrated.delete(5);
  migrated.add(4);
  await confirm.check();
  await verify.click();
  await upgrade.getByText(/Pause and verify these hosts.*host5/).waitFor();
  assert.equal(await copy.count(), 0);
  migrated.add(5);
  await confirm.check();
  await verify.click();
  await copy.waitFor();
  for (const [method, source] of [
    ["Git checkout", "git"], ["Source archive", "archive"], ["Prebuilt image", "image"],
  ]) {
    const option = upgrade.getByRole("radio", { name: method });
    if (method === "Git checkout") assert.equal(await option.getAttribute("aria-checked"), "true");
    else await option.click();
    assert.ok(await copy.isDisabled());
    await upgrade.getByRole("checkbox").check();
    await copy.click();
    assert.equal(await page.locator("body").getAttribute("data-copied-command"),
      "python3 scripts/xdesk-maintenance.py upgrade " + stable + " --source " + source + " --prepared");
  }
  failInspection = true;
  await inspect.click();
  await upgrade.getByText(/Could not verify hosts/).waitFor();
  assert.equal(await copy.count(), 0);
  failInspection = false;
  await check.click();
  await upgrade.getByText(/Target v99.0.0 falls outside.*--check-upgrade/).waitFor();
  assert.equal(await copy.count(), 0);
  migrated.clear();
  await check.click();
  await upgrade.getByText("No newer stable release", { exact: true }).waitFor();
  await upgrade.getByText("4 hosts may become unreachable").waitFor();
  assert.equal(await copy.count(), 0);
  assert.equal(inspected, 9);
  assert.equal(catalogRequests, 3);
  assert.deepEqual(writes, []);
  assert.deepEqual(violations, []);
  console.log("Verified admin inventory, mixed-version limits, pilot and later batches, rollback detection and three version-pinned Compose sources.");
} finally {
  await browser.close();
}
