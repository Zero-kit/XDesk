// Run after npm run build with the same Playwright setup as i18n-layout.mjs.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { resolve, sep } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const dist = resolve("../server/internal/webui/dist");
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  for (const theme of ["light", "dark"]) {
    const page = await browser.newPage({ viewport: { width: 272, height: 140 } });
    await page.addInitScript(theme => {
      localStorage.setItem("xdesk_theme_mode", theme);
      window.__TAURI_INTERNALS__ = { invoke: async command => command === "list_host_sessions"
        ? [{ session: "session", peer: "peer", source: "Test controller" }]
        : null };
    }, theme);
    await page.route("http://xdesk.test/**", route => {
      const path = new URL(route.request().url()).pathname;
      const file = resolve(dist, path === "/" ? "index.html" : `.${path}`);
      if (!file.startsWith(dist + sep) || (path !== "/" && !path.startsWith("/assets/"))) {
        return route.fulfill({ status: 404 });
      }
      return route.fulfill({ path: file });
    });
    await page.goto("http://xdesk.test/?host-sessions=1");
    const capsule = page.locator("main");
    await capsule.waitFor();
    for (const selector of ["html", "body", "#root"]) {
      assert.equal(await page.locator(selector).evaluate(el => getComputedStyle(el).backgroundColor),
        "rgba(0, 0, 0, 0)", `${selector} should be transparent in ${theme} mode`);
    }
    assert.notEqual(await capsule.evaluate(el => getComputedStyle(el).backgroundColor), "rgba(0, 0, 0, 0)");
    const opposite = theme === "light" ? "dark" : "light";
    await page.evaluate(theme => {
      const channel = new BroadcastChannel("xdesk-host-badge-appearance");
      channel.postMessage({ theme, language: "zh-CN" });
      channel.close();
    }, opposite);
    await capsule.getByText("控制中").waitFor();
    assert.equal(await page.locator("html").evaluate(el => el.classList.contains("dark")), opposite === "dark");
    assert.deepEqual(await page.evaluate(() => [localStorage.xdesk_theme_mode, localStorage.getItem("xdesk_language")]), [theme, null]);
    await page.goto("http://xdesk.test/");
    assert.notEqual(await page.locator("body").evaluate(el => getComputedStyle(el).backgroundColor), "rgba(0, 0, 0, 0)");
    await page.close();
  }
  console.log("Host session window has transparent corners in light and dark mode");
} finally {
  await browser.close();
}
