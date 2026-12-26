// Run against the standalone product page with a local release fixture only.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const { chromium } = createRequire(import.meta.url)("playwright");
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage({ locale: "en-US" });
  page.setDefaultTimeout(4000);
  const errors = [];
  page.on("pageerror", err => errors.push(err.message));
  const releases = "https://github.com/Zero-kit/XDesk/releases";
  const catalog = { schema: 1, releases: [{
    tag_name: "v1.2.3", prerelease: false, published_at: "2026-01-01T00:00:00Z",
    html_url: releases + "/tag/v1.2.3",
    assets: [{ name: "XDesk-arm64.dmg", size: 4096, browser_download_url: releases + "/download/v1.2.3/XDesk-arm64.dmg" }],
  }] };
  await page.route("**/*", route => {
    const { origin, pathname } = new URL(route.request().url());
    if (origin !== "http://localhost") return route.abort();
    if (pathname === "/") return route.fulfill({ path: fileURLToPath(new URL("../../site/index.html", import.meta.url)) });
    if (pathname.endsWith(".json")) return route.fulfill({ json: catalog });
    return route.abort();
  });
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "clipboard", { value: {
      writeText: async value => { document.body.dataset.copied = value; },
    } });
  });
  await page.goto("http://localhost/#docs/ops");
  const copy = page.locator("#doc-content .code-copy");
  for (const lang of ["zh", "en"]) {
    await page.locator('[data-lang="' + lang + '"]').click();
    await copy.click();
    assert.equal(await page.locator("body").getAttribute("data-copied"), 'sqlite3 data/xdesk.db ".backup data/xdesk-backup.db"');
    await page.evaluate(() => delete document.body.dataset.copied);
  }
  await page.evaluate(() => {
    navigator.clipboard.writeText = async () => { throw new Error("denied"); };
  });
  await copy.click();
  assert.match(await page.locator("#toast").innerText(), /Clipboard unavailable/);
  await page.locator('[data-nav="home"]').click();
  for (const tab of ["compose", "run", "bin"]) {
    await page.locator('[data-deploy-tab="' + tab + '"]').click();
    const code = await page.locator("#deploy-code-body").textContent();
    assert.match(code, /XDESK_TURN_DENY_PRIVATE=true/);
    assert.doesNotMatch(code, /XDESK_PUBLIC_HOST=desk.example.com/);
    if (tab !== "bin") assert.match(code, /-o 10001 -g 10001/);
  }
  await page.locator('[data-nav="download"]').click();
  await page.getByText("XDesk-arm64.dmg").waitFor();
  await page.locator('[data-os-filter="Android"]').click();
  assert.match(await page.locator("#dl-grid").innerText(), /No installer/);
  assert.deepEqual(errors, []);
  console.log("Verified site backup copy, permission denial, Docker settings and unavailable downloads.");
} finally {
  await browser.close();
}
