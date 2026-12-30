// Run after npm run build with the Playwright setup used by i18n-layout.mjs.
import assert from "node:assert/strict";
import { buildFixture, launchBrowser, productionCSS } from "./ui-fixture.mjs";

const css = productionCSS();
const deviceName = "ONEXPLAYER-EngineeringWorkstation-EastLab-BuildMachine-0123456789";
const fixture = await buildFixture(`
    import { useState } from "react";
    import { DevicesPage } from "./src/pages/DevicesPage";
    import { CommandPalette } from "./src/components/CommandPalette";
    import { openAccountSync } from "./src/lib/accountSync";
    import { openToolWindow } from "./src/lib/toolWindow";
    import { createRoot } from "react-dom/client";
    import { StreamOverlayContext } from "./src/components/ui";
    import { TransferTray } from "./src/components/TransferTray";
    import { setLanguage } from "./src/i18n";
    setLanguage(document.body.dataset.language);
    let account = { sync_rev: 0, preferences: {}, device_preferences: [] };
    openAccountSync("http://localhost", "test", {
      fetch: async () => account,
      patch: async (fields, device_id) => {
        account = { ...account, sync_rev: account.sync_rev + 1, device_preferences: [{ device_id, ...fields }] };
        return { sync_rev: account.sync_rev };
      },
    });
    const queue = {
      tasks: [{ id: "file", name: "test.txt", source: {path: "/test.txt"}, state: "transferring", bytes: 512, total: 1024 }],
      limit: 0, finished: () => false, setRate() {},
    };
    const device = {
      id: "remote", name: "${deviceName}", os: "darwin",
      gpu: "AMD Radeon", version: "0.6.3-dev.9", codecs: "h264", group_name: "A",
      resolution: "3840x2160", refresh_rate: 120,
      online: true, privacy_active: false, allow_remote_control: true,
    };
    function Fixture() {
      const [loading, setLoading] = useState(true);
      const [policy, setPolicy] = useState({});
      const [palette, showPalette] = useState(false);
      window.setToolPolicy = setPolicy;
      window.showPalette = () => showPalette(true);
      const desktop = {...device, ...policy};
      window.finishDeviceLoad = () => setLoading(false);
      return <>
        <main className="w-full max-w-sm">
          <DevicesPage loading={loading} serverVersion="0.6.3-dev.9" devices={loading ? [] : [
            desktop, { ...device, id: "phone", name: "Test Phone", os: "android", version: "v0.6.3-dev.8", allow_remote_control: false },
          ]} mode="desktop" onOpenTool={(device, tool, notify) => openToolWindow("desktop",device,tool,{notify})} onConnect={(_, viewOnly) => {
            document.body.dataset.connection = viewOnly ? "view" : "control";
          }} />
        </main>
        <CommandPalette open={palette} mode="desktop" devices={[desktop]}
          onClose={() => showPalette(false)} onOpenTool={(_, tool) => window.openedTool = tool} />
        <StreamOverlayContext.Provider value={true}>
          <TransferTray queue={queue} />
        </StreamOverlayContext.Provider>
      </>;
    }
    createRoot(document.querySelector("#root")).render(<Fixture />);
  `);
const browser = await launchBrowser();
try {
  async function checkDevices(lang, descriptions, hasTouch) {
    const page = await browser.newPage({ hasTouch, viewport: { width: 320, height: 760 }, reducedMotion: "reduce" });
    page.setDefaultTimeout(4000);
    await page.setContent(`<!doctype html><html lang="${lang}"><style>${css}</style><body class="p-3" data-language="${lang}"><div id="root"></div></body></html>`);
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    const english = lang === "en-US";
    await page.getByRole("status").getByText(english ? "Loading devices" : "正在加载设备").waitFor({ state: "attached" });
    assert.equal(await page.locator("article").count(), 0);
    await page.evaluate(() => window.finishDeviceLoad());
    const computers = page.getByRole("region", { name: english ? "Computers" : "电脑" });
    const mobile = page.getByRole("region", { name: english ? "Mobile devices" : "移动端" });
    const article = computers.locator("article");
    await article.waitFor();
    assert.equal(((await article.innerText()).match(/AMD Radeon/g) || []).length, 1);
    const version = article.getByText("v0.6.3-dev.9", { exact: true });
    await version.waitFor();
    assert.ok(await version.evaluate(el => el.scrollWidth <= el.clientWidth));
    assert.ok(await article.getByText("3840x2160 · 120 Hz", { exact: true }).isVisible());
    const outdated = mobile.locator('[data-tip*="v0.6.3-dev.8"][data-tip*="v0.6.3-dev.9"]');
    assert.equal(await outdated.innerText(), "v0.6.3-dev.8");
    const activate = control => hasTouch ? control.tap() : control.click();
    const filters = page.locator("main button[aria-pressed]");
    const sizes = await filters.evaluateAll(nodes => nodes.map(el => [el.offsetWidth, el.offsetHeight]));
    assert.equal(sizes.length, 3);
    assert.ok(sizes.every(([w, h]) => hasTouch ? w >= 40 && h >= 40 : h === 28), JSON.stringify(sizes));
    const group = page.getByRole("button", { name: "A", exact: true });
    await activate(group);
    assert.equal(await group.getAttribute("aria-pressed"), "true");
    await activate(page.getByRole("button", { name: english ? "All" : "全部", exact: true }));
    assert.equal(await group.getAttribute("aria-pressed"), "false");

    const actions = article.getByRole("button", { name: english ? "Device actions" : "设备操作" });
    if (!hasTouch) {
      await article.click({ button: "right" });
      const contextActions = page.getByRole("menuitem");
      await contextActions.first().waitFor();
      const labels = await contextActions.allTextContents();
      await page.keyboard.press("Escape");
      await contextActions.first().waitFor({ state: "hidden" });
      await actions.click();
      await contextActions.first().waitFor();
      assert.deepEqual(await contextActions.allTextContents(), labels);
      await page.keyboard.press("Escape");
      await contextActions.first().waitFor({ state: "hidden" });
    }
    await activate(actions);
    await activate(page.getByRole("menuitem", { name: english ? "Star device" : "星标置顶" }));
    const star = article.getByRole("img", { name: english ? "Starred" : "已加星标" });
    await star.waitFor();
    const title = article.getByRole("button", { name: (english ? "Device details" : "设备详情") + " · " + deviceName });
    assert.equal(await title.getAttribute("data-tip"), deviceName);
    assert.ok(await title.evaluate(el => el.scrollWidth > el.clientWidth && getComputedStyle(el).textOverflow === "ellipsis"));
    assert.ok(await star.evaluate(el => {
      const rect = el.getBoundingClientRect();
      const heading = el.closest("h2");
      return rect.width >= 12 && rect.left >= heading.querySelector("button").getBoundingClientRect().right &&
        rect.right <= heading.getBoundingClientRect().right + 1;
    }), "Long names must leave the star visible");
    await activate(title);
    await page.getByRole("dialog").locator("dd").filter({ hasText: deviceName }).waitFor();
    await page.keyboard.press("Escape");
    await page.getByRole("dialog").waitFor({ state: "hidden" });
    await page.setViewportSize({ width: 360, height: 760 });
    const preview = article.locator("button:has(+ .preview-refresh)");
    await page.keyboard.press("Tab");
    await preview.focus();
    assert.ok(await preview.evaluate(el => {
      const ring = getComputedStyle(el, "::after");
      return el.matches(":focus-visible") && ring.content !== "none" && ring.boxShadow.includes("inset");
    }), "Device preview keyboard focus ring must be drawn over the image");
    await mobile.locator("article").getByText("Test Phone", { exact: true }).waitFor();
    const search = page.getByRole("searchbox");
    await search.fill("unmatched device");
    await page.getByRole("status").getByText(english ? "No matching devices" : "未找到匹配设备").waitFor();
    await page.getByRole("button", { name: english ? "Clear filters" : "清空筛选" }).click();
    assert.equal(await search.inputValue(), "");
    await search.fill("ONEX");
    await mobile.waitFor({ state: "hidden" });
    await page.getByRole("button", { name: english ? "Clear search" : "清空搜索" }).click();
    assert.equal(await search.inputValue(), "");
    await mobile.waitFor();

    const trigger = article.locator(".device-connect-menu");
    const primary = trigger.locator("xpath=preceding-sibling::button");
    const menu = page.getByRole("menu");
    const items = menu.getByRole("menuitem");
    assert.ok(await article.locator(".device-heading h2").isVisible());
    await trigger.click();
    await items.first().waitFor();
    await page.evaluate(() => Promise.all(document.getAnimations().map(a => a.finished)));
    const [anchor, panel] = await Promise.all([primary.boundingBox(), menu.boundingBox()]);
    assert.ok(Math.abs(anchor.x - panel.x) <= 1);
    assert.ok(panel.width >= 220 && panel.x + panel.width <= 360);
    for (const [index, description] of descriptions.entries()) {
      assert.match(await items.nth(index).textContent(), description);
      assert.equal(await items.nth(index).locator("svg").count(), 1);
      assert.ok(await items.nth(index).locator("svg").isVisible());
    }
    await page.keyboard.press("Escape");
    await menu.waitFor({ state: "hidden" });
    await page.waitForFunction(el => el === document.activeElement, await trigger.elementHandle());
    await trigger.click();
    await items.first().click();
    assert.equal(await page.locator("body").getAttribute("data-connection"), "control");
    await page.waitForFunction(el => el === document.activeElement, await trigger.elementHandle());
    await page.keyboard.press("Enter");
    await items.first().waitFor();
    await page.keyboard.press("ArrowDown");
    await page.waitForFunction(el => document.activeElement === el, await items.nth(1).elementHandle());
    await page.keyboard.press("Enter");
    assert.equal(await page.locator("body").getAttribute("data-connection"), "view");
    await primary.click();
    assert.equal(await page.locator("body").getAttribute("data-connection"), "control");
    await actions.click();
    await menu.getByRole("menuitem", { name: english ? "Port forwarding" : "端口转发" }).click();
    await article.getByRole("alert").filter({hasText: english ? "Could not open tool window" : "无法打开工具窗口"}).waitFor();
    const tray = page.locator("aside");
    assert.ok(await tray.evaluate(el => Boolean(el.closest(".dark"))));
    assert.ok(await tray.evaluate(el => (getComputedStyle(el).backgroundColor.match(/\d+/g) ?? []).slice(0, 3).every(value => Number(value) < 40)));
    await tray.getByRole("combobox").click();
    assert.ok(await page.getByRole("listbox").evaluate(el => Boolean(el.closest(".dark"))));
    await page.keyboard.press("Escape");
    const files = article.getByRole("button", { name: english ? "File manager" : "文件管理" });
    const terminal = article.getByRole("button", { name: english ? "Remote terminal" : "远程终端" });
    await files.waitFor();
    await terminal.waitFor();
    await page.evaluate(() => window.setToolPolicy({ files_available: false, terminal_available: false }));
    await files.waitFor({ state: "detached" });
    await terminal.waitFor({ state: "detached" });
    assert.ok(await primary.isVisible());
    await page.evaluate(() => window.setToolPolicy({ files_available: false, terminal_available: true }));
    await terminal.waitFor();
    await activate(title);
    const details = page.getByRole("dialog");
    const value = label => details.locator("dt").filter({ hasText: label }).locator("xpath=following-sibling::dd[1]").innerText();
    assert.equal(await value(english ? "File manager" : "文件管理"), english ? "Off" : "关闭");
    assert.equal(await value(english ? "Remote terminal" : "远程终端"), english ? "On" : "开启");
    await page.keyboard.press("Escape");
    await details.waitFor({ state: "hidden" });
    await page.evaluate(() => window.showPalette());
    const dialog = page.getByRole("dialog");
    const input = dialog.getByRole("combobox");
    await input.waitFor();
    assert.equal(await dialog.locator("kbd").filter({ hasText: "⇧ ↵" }).count(), 0);
    await input.press("Shift+Enter");
    assert.equal(await page.evaluate(() => window.openedTool), undefined);
    assert.ok(await input.isVisible());
    await input.press("Alt+Enter");
    assert.equal(await page.evaluate(() => window.openedTool), "terminal");
    await page.close();
  }
  for (const [lang, descriptions] of [
    ["en-US", [/Stream with remote keyboard/, /Watch the remote screen without sending input/]],
    ["zh-CN", [/打开串流，可操作远端键鼠/, /观看远端画面，不向远端发送操作/]],
  ]) {
    for (const hasTouch of [false, true]) await checkDevices(lang, descriptions, hasTouch);
  }
  console.log("Passed device skeletons, touch filters, long starred names, tool policy, keyboard navigation and dark stream transfers.");
} finally {
  await browser.close();
}
