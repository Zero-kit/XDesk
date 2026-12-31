// Run after npm run build with the same Playwright setup as i18n-layout.mjs.
import assert from "node:assert/strict";
import { launchBrowser } from "./ui-fixture.mjs";
import { resolve, sep } from "node:path";

const dist = resolve("../server/internal/webui/dist");
const browser = await launchBrowser();
try {
  for (const theme of ["light", "dark"]) {
    const page = await browser.newPage({ viewport: { width: 272, height: 140 } });
    await page.addInitScript(theme => {
      localStorage.setItem("xdesk_theme_mode", theme);
      window.sessions = [{ session: "session", peer: "peer", source: "Test controller" }];
      window.reads = 0;
      window.__TAURI_INTERNALS__ = {
        transformCallback: callback => callback,
        invoke: async (command, args) => {
          if (command === "plugin:event|listen" && args.event === "xdesk-host-sessions-changed") {
            window.changed = args.handler;
            return 1;
          }
          if (command === "list_host_sessions") {
            window.reads++;
            return window.sessions.slice();
          }
          return null;
        },
      };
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
    await page.evaluate(() => {
      window.sessions.push({ session: "two", peer: "second", source: "Second controller" });
      window.changed({});
    });
    await capsule.getByText("· 2", { exact: true }).waitFor({ timeout: 2000 });
    await page.waitForTimeout(650);
    assert.equal(await page.evaluate(() => window.reads), 2);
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
