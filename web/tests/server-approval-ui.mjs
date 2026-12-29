// Exercise the same production entry that Tauri loads into its approval child.
import assert from "node:assert/strict";
import { join } from "node:path";
import { launchBrowser } from "./ui-fixture.mjs";

const dist = process.env.XDESK_TEST_WEB_DIST ?? "../server/internal/webui/dist";
const fingerprint = "02468ACE13579BDF".repeat(4);
const browser = await launchBrowser();
try {
  for (const [locale, theme, width, decision] of [
    ["zh-CN", "light", 460, "approve"],
    ["en-US", "dark", 340, "cancel"],
    ["en-US", "light", 460, "switch"],
    ["zh-CN", "dark", 460, "invalid"],
  ]) {
    const server = decision === "switch" ? "http://desk.test:8080/" : "https://desk.test:8443/";
    const proposal = { server, fingerprint: decision === "switch" ? null : decision === "invalid" ? "invalid" : fingerprint };
    const page = await browser.newPage({ locale, viewport: { width, height: decision === "switch" ? 238 : 318 } });
    page.setDefaultTimeout(4000);
    const external = [];
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    await page.addInitScript(({ proposal, theme }) => {
      window.__XDESK_SERVER_APPROVAL__ = Object.freeze(proposal);
      localStorage.setItem("xdesk_theme_mode", theme);
      window.calls = [];
      window.__TAURI_INTERNALS__ = { invoke: async (name, args) => window.calls.push({ name, args }) };
      Object.defineProperty(navigator, "clipboard", { value: { writeText: async text => { window.copied = text; } } });
    }, { proposal, theme });
    await page.route("**/*", route => {
      const { origin, pathname } = new URL(route.request().url());
      if (origin !== "http://localhost" || pathname.startsWith("/api/")) {
        external.push(pathname);
        return route.abort();
      }
      return route.fulfill({ path: join(dist, pathname === "/" ? "index.html" : pathname) });
    });
    await page.goto("http://localhost/");
    const dialog = page.getByRole("alertdialog");
    await dialog.getByText(server, { exact: true }).waitFor();
    assert.equal(await page.evaluate(() => document.documentElement.classList.contains("dark")), theme === "dark");
    assert.equal(await page.evaluate(() => document.activeElement.textContent), locale === "zh-CN" ? "取消" : "Cancel");
    const approve = dialog.getByRole("button", {name: /Trust certificate|信任此证书|Switch server/});
    assert.deepEqual(await page.evaluate(() => window.calls), []);
    if (decision === "approve" || decision === "cancel") {
      assert.equal(await dialog.locator("code").textContent(), fingerprint);
      assert.equal(await dialog.locator("code span").count(), 8);
      assert.ok(await dialog.locator("code").evaluate(el => el.scrollWidth <= el.clientWidth));
      await dialog.getByRole("button", { name: /Copy .*SHA-256|复制.*SHA-256/ }).click();
      assert.equal(await page.evaluate(() => window.copied), fingerprint);
    } else if (decision === "invalid") {
      await dialog.getByRole("alert").waitFor();
      assert.ok(await approve.isDisabled());
    } else {
      await dialog.getByText(/plain text/).waitFor();
      assert.equal(await dialog.locator("code").count(), 0);
    }
    assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight));
    if (process.env.XDESK_UI_SNAPSHOTS) await page.screenshot({ path: join(process.env.XDESK_UI_SNAPSHOTS, decision + ".png") });
    const allow = decision === "approve" || decision === "switch";
    if (allow) await approve.click();
    else await page.keyboard.press("Escape");
    await page.waitForFunction(() => window.calls.length > 0);
    assert.deepEqual(await page.evaluate(() => window.calls), [{ name: "answer_server_approval", args: { approve: allow } }]);
    assert.deepEqual(external, []);
    assert.deepEqual(errors, []);
    await page.close();
  }
  console.log("Server approval, cancellation, full fingerprint copy, invalid data and HTTP warning passed.");
} finally {
  await browser.close();
}
