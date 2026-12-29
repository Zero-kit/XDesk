// Browser regression against the production build with local fixtures only.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { join } from "node:path";
import { APP_VERSION, GITHUB_REPO } from "../src/lib/product.ts";

const { chromium } = createRequire(import.meta.url)("playwright");
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage({ locale: "en-US", reducedMotion: "reduce" });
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
    if (origin === `https://${GITHUB_REPO.split("/")[0].toLowerCase()}.github.io`) {
      return route.fulfill({ json: { schema: 1, releases: [{ tag_name: "v99.0.0", notes: "Server release notes" }] } });
    }
    if (origin !== "http://localhost") return route.abort();
    if (["/api/admin/settings", "/api/admin/users", "/api/auth/sessions"].includes(pathname)) settingsRequests.push(pathname);
    if (pathname === "/api/admin/settings" && route.request().method() === "PATCH") {
      const patch = route.request().postDataJSON();
      Object.assign(routes[pathname], patch, { effective_turn_url: patch.turn_url });
    }
    if (pathname.startsWith("/api/")) return route.fulfill({ json: routes[pathname] || {} });
    return route.fulfill({ path: join("../server/internal/webui/dist", pathname === "/" ? "index.html" : pathname) });
  });
  await page.goto("http://localhost/");
  await page.evaluate(() => localStorage.setItem("xdesk_auth_token", "local-fixture"));
  const openAccount = async () => {
    await page.reload();
    await page.locator("nav").getByText("Account & security", { exact: true }).click();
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
  await upgrade.getByRole("button", { name: "Check for server updates" }).click();
  await upgrade.getByText("Server release notes", { exact: true }).waitFor();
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
  await upgrade.getByRole("button", { name: "Copy Docker Compose upgrade command" }).click();
  assert.equal(await page.locator("body").getAttribute("data-copied-command"), "docker compose pull && docker compose up -d");
  console.log("Verified administrator-only server upgrade placement, version check and command copy.");
} finally {
  await browser.close();
}
