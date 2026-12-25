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
  const routes = {
    "/api/health": { initialized: true, version: APP_VERSION },
    "/api/auth/me": { user },
    "/api/auth/sessions": { current_session_id: "session", sessions: [] },
    "/api/devices": { devices: [] },
    "/api/account/update-channel": { account_update_channel: "stable", devices: [] },
    "/api/admin/settings": { total_users: 1, online_hosts: 0, online_controllers: 1 },
    "/api/admin/users": { users: [user] },
  };
  await page.route("**/*", route => {
    const { origin, pathname } = new URL(route.request().url());
    if (origin === `https://${GITHUB_REPO.split("/")[0].toLowerCase()}.github.io`) {
      return route.fulfill({ json: { schema: 1, releases: [{ tag_name: "v99.0.0", notes: "Server release notes" }] } });
    }
    if (origin !== "http://localhost") return route.abort();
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
  await page.getByRole("tab", { name: "Server configuration" }).click();
  const serverCard = page.locator("section").filter({ has: page.getByRole("heading", { name: "Server settings", exact: true }) });
  const upgrade = serverCard.locator("details").filter({ hasText: "Server upgrade" });
  await upgrade.waitFor();
  assert.equal(await upgrade.evaluate(el => el.open), false);
  assert.equal(await page.locator("section").filter({ has: page.locator("#about-xdesk") }).getByText(/^Server upgrade/).count(), 0);
  await upgrade.locator("summary").click();
  await upgrade.getByRole("button", { name: "Check for server updates" }).click();
  await upgrade.getByText("Server release notes", { exact: true }).waitFor();
  await page.evaluate(() => Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: async value => { document.body.dataset.copiedCommand = value; } },
  }));
  await upgrade.getByRole("button", { name: "Copy Docker Compose upgrade command" }).click();
  assert.equal(await page.locator("body").getAttribute("data-copied-command"), "docker compose pull && docker compose up -d");
  console.log("Verified administrator-only server upgrade placement, version check and command copy.");
} finally {
  await browser.close();
}
