// Run against the production build with Playwright and CHROMIUM_PATH, like session-ui.mjs.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage({ hasTouch: true, locale: "en-US", colorScheme: "light", viewport: { width: 360, height: 540 } });
  page.setDefaultTimeout(3000);
  await page.route("**/*", route => {
    const { origin, pathname } = new URL(route.request().url());
    if (origin !== "http://localhost") return route.abort();
    if (pathname.startsWith("/api/")) return route.fulfill({ json: { status: "ok", initialized: true, registration_open: true, version: "fixture" } });
    return route.fulfill({ path: join("../server/internal/webui/dist", pathname === "/" ? "index.html" : pathname) });
  });
  await page.goto("http://localhost/");
  const language = page.locator("button[data-tip]:has(svg.lucide-languages)");
  const tip = page.getByRole("tooltip");
  await language.evaluate(el => {
    el.addEventListener("pointerover", () => {
      const start = performance.now();
      const observer = new MutationObserver(() => {
        if (!document.querySelector('[role="tooltip"]')) return;
        el.dataset.firstDelay = String(performance.now() - start);
        observer.disconnect();
      });
      observer.observe(document.body, { childList: true, subtree: true });
    }, { once: true });
  });
  await language.hover();
  await tip.waitFor();
  assert.ok(Number(await language.getAttribute("data-first-delay")) >= 240);
  assert.equal(await tip.innerText(), await language.getAttribute("data-tip"));
  assert.ok(await tip.evaluate(el => el.parentElement.parentElement === document.body && getComputedStyle(el).pointerEvents === "none"));

  await page.evaluate(() => {
    const stage = document.createElement("div");
    stage.id = "stage";
    stage.style.cssText = "position:fixed;inset:0;z-index:110;overflow:hidden";
    stage.innerHTML = `
      <button id="first" data-tip="Search" data-tip-kbd="Ctrl+K" aria-describedby="existing"
        style="position:absolute;top:0;left:0"><span>Search</span></button>
      <button id="last" data-tip-truncate data-tip="device" style="position:absolute;bottom:0;right:0;
        white-space:nowrap;overflow:hidden;text-overflow:ellipsis;width:100px">device</button>`;
    document.body.append(stage);
  });
  const first = page.locator("#first");
  const last = page.locator("#last");
  await first.hover();
  assert.equal(await tip.count(), 1);
  assert.equal(await tip.locator("kbd").innerText(), "Ctrl+K");
  const keyColors = await tip.locator("kbd").evaluate(el => {
    const style = getComputedStyle(el);
    return [style.color, style.backgroundColor];
  });
  assert.notEqual(...keyColors, "Shortcut text must contrast with its HUD key background in light mode");
  assert.match(await first.getAttribute("aria-describedby"), /^existing .+/);
  const top = await tip.boundingBox();
  assert.ok(top.x >= 8 && top.y >= (await first.boundingBox()).height);
  await last.hover();
  await tip.waitFor({ state: "hidden" });
  assert.equal(await tip.count(), 0);
  assert.equal(await first.getAttribute("aria-describedby"), "existing");
  await last.evaluate(el => { el.textContent = el.dataset.tip = "x".repeat(140); });
  await first.hover();
  await tip.waitFor();
  await last.hover();
  assert.equal(await tip.count(), 1);
  assert.equal(await tip.innerText(), "x".repeat(140));
  const bottom = await tip.boundingBox();
  assert.ok(bottom.x + bottom.width <= 352 && bottom.y + bottom.height < (await last.boundingBox()).y);
  await last.evaluate(el => { el.style.width = "auto"; el.textContent = el.dataset.tip = "short"; });
  await tip.waitFor({ state: "hidden" });
  await last.evaluate(el => {
    el.dataset.tipTruncate = "lines";
    el.style.cssText = "position:absolute;right:0;bottom:0;width:80px;overflow:hidden;display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical";
    el.textContent = el.dataset.tip = "long path ".repeat(10);
  });
  await first.hover();
  await last.hover();
  await tip.waitFor();
  await last.evaluate(el => { el.textContent = el.dataset.tip = "short"; });
  await tip.waitFor({ state: "hidden" });
  await last.evaluate(el => { delete el.dataset.tipTruncate; });
  await first.hover();
  await tip.waitFor();
  await last.hover();
  await page.waitForTimeout(320);
  assert.equal(await tip.count(), 0, "A fully visible label should not echo");
  await last.evaluate(el => { el.dataset.tip = "Additional information"; });
  await first.hover();
  await tip.waitFor();
  await page.keyboard.press("Escape");
  await tip.waitFor({ state: "hidden" });
  assert.equal(await tip.count(), 0);
  await first.tap();
  await page.waitForTimeout(300);
  await tip.waitFor({ state: "hidden" });
  assert.equal(await tip.count(), 0);
  await page.keyboard.press("Tab");
  await tip.waitFor();
  await last.dispatchEvent("scroll", { bubbles: false });
  await tip.waitFor({ state: "hidden" });
  assert.equal(await tip.count(), 0);
  await page.mouse.move(180, 270);
  await first.hover();
  await tip.waitFor();
  await page.mouse.down();
  await tip.waitFor({ state: "hidden" });
  assert.equal(await tip.count(), 0);
  await page.mouse.up();
  await page.evaluate(() => document.querySelector("#stage").requestFullscreen());
  await last.hover();
  await page.locator("#stage [role=tooltip]").waitFor();
  await tip.waitFor();
  await last.evaluate(el => el.remove());
  await tip.waitFor({ state: "hidden" });
  await page.evaluate(() => document.exitFullscreen());
  await page.waitForFunction(() => !document.fullscreenElement);
  await first.evaluate(el => {
    el.style.top = "50%";
    el.dataset.tip = "Show controls · Drag to reposition";
    el.dataset.tipKbd = "Ctrl+Shift+H";
  });
  for (const [width, height] of [[260, 200], [320, 560], [900, 330]]) {
    await page.setViewportSize({ width, height });
    await page.mouse.move(width - 1, 1);
    await first.hover();
    await tip.waitFor();
    assert.ok(await tip.evaluate(el => {
      const r = el.getBoundingClientRect();
      const k = el.querySelector("kbd");
      return r.left >= 7 && r.right <= innerWidth - 7 && r.top >= 7 && r.bottom <= innerHeight - 7 &&
        el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight &&
        k.offsetHeight < 2 * parseFloat(getComputedStyle(k).lineHeight);
    }), "Shortcut or label clipped at " + width);
  }
  await first.evaluate(el => {
    delete el.dataset.tipKbd;
    el.dataset.tip = "VeryLongDirectoryName/".repeat(30);
  });
  assert.ok(await tip.evaluate(el => el.scrollHeight <= el.clientHeight && el.scrollWidth <= el.clientWidth));
  await first.evaluate(el => { el.dataset.tip = "Error: unable to download installer.\n".repeat(50); });
  await tip.hover();
  await page.mouse.wheel(0, 1500);
  await page.waitForFunction(() => document.querySelector('[role="tooltip"]').scrollTop > 0);
  assert.ok(await tip.isVisible());
  await page.keyboard.press("Escape");
  await tip.waitFor({ state: "hidden" });
  console.log("Tooltip timing, keyboard, touch, truncation, placement and fullscreen passed.");
} finally {
  await browser.close();
}
