// Run after npm run build with the same Playwright setup as i18n-layout.mjs.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { readdirSync, readFileSync } from "node:fs";
import { build } from "esbuild";

const { chromium } = createRequire(import.meta.url)("playwright");
const assets = "../server/internal/webui/dist/assets/";
const css = readFileSync(assets + readdirSync(assets).find(name => /^index-.*\.css$/.test(name)), "utf8");
const fixture = await build({
  bundle: true, write: false, jsx: "automatic",
  define: { "process.env.NODE_ENV": '"production"', "import.meta.env": "{}" },
  stdin: { resolveDir: process.cwd(), loader: "jsx", contents: `
    import { createRoot } from "react-dom/client";

    import { DisplaysMenu } from "./src/components/stream/StreamHudMenus";
    import { StreamMetricsOverlay } from "./src/components/stream/StreamMetricsOverlay";
    import { CommandPalette } from "./src/components/CommandPalette";
    import { StreamInputPage } from "./src/pages/StreamInputPage";
    import { DEFAULT_PREFS } from "./src/lib/prefs";
    import { StreamHudBar } from "./src/components/stream/StreamHudBar";
    import { StreamStageOverlay } from "./src/components/stream/StreamStageOverlay";
    import { TouchControlBar } from "./src/components/stream/TouchControlBar";
    import { openToolWindow } from "./src/lib/toolWindow";
    import { setLanguage } from "./src/i18n";
    setLanguage("en-US");
    window.sent = [];
    function Fixture() {

      return <div>
        <StreamHudBar hudCollapsed displays={[]} />
        <TouchControlBar visible zoomScale={1} sendCtrl={msg => sent.push(JSON.parse(msg))} />
        <button onClick={() => openToolWindow("web", {id:"pc/1",name:"Demo"}, "files")}>Files</button>
      </div>;
    }
    const root = createRoot(document.querySelector("#root"));
    root.render(<Fixture />);
    window.showShortcutLabels = () => root.render(<>
      <StreamInputPage mode="desktop" prefs={DEFAULT_PREFS} />
      <CommandPalette open devices={[]} mode="desktop" />
    </>);
    window.showDisplays = (active = 1, count = 5) => root.render(<StreamHudBar
      displays={Array.from({ length: count }, (_, i) => ({
        id: i + 1, name: "Display " + (i + 1), is_main: i === 0, is_virtual: i === 1,
        width: 2560, height: 1440, refresh_rate: 60,
      }))}
      activeDisplayId={active} onSelectDisplay={id => sent.push(id)} connState="connected" />);
    window.showTools = () => root.render(<StreamHudBar displays={[{id:1,name:"Display 1"},{id:2,name:"Display 2"}]} activeDisplayId={1} connState="connected"
      onOpenTool={tool => openToolWindow("web", {id:"pc/1",name:"Demo"}, tool)} />);
    window.showPanels = () => root.render(<>
      <DisplaysMenu displays={[{id:1, name:"Display".repeat(60), is_main:true, is_virtual:true,
        width:3840, height:2160, refresh_rate:120}]} />
      <StreamMetricsOverlay stats={{fps:120, rttMs:1234, videoKbps:65000}}
        fpsCap={120} fpsHistory={[]} expanded={false} />
    </>);
    window.showError = () => root.render(<StreamStageOverlay connState="error" connError={"x".repeat(500)} />);
  ` },
});
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage({ viewport: { width: 800, height: 600 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(7000);
  await page.context().route("**/*", route => route.fulfill({ contentType: "text/html", body:
    `<!doctype html><html lang="en"><style>${css}</style><body><div id="root"></div></body></html>` }));
  await page.goto("http://localhost/");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  const button = name => page.getByRole("button", { name, exact: true });
  await button("Keyboard").click();
  const input = page.getByRole("textbox");
  await input.fill("pinyin");
  for (const options of [{ isComposing: true }, { keyCode: 229 }]) {
    await input.dispatchEvent("keydown", { key: "Enter", ...options });
  }
  assert.deepEqual(await page.evaluate(() => sent), []);
  await input.fill("拼音");
  await input.press("Enter");
  assert.equal(await page.evaluate(() => sent[0].text), "拼音");

  const popup = page.waitForEvent("popup");
  await button("Files").click();
  const files = await popup;
  await files.waitForURL("http://localhost/?files=pc%2F1");
  await files.evaluate(() => {
    window.transfer = "running";
    window.addEventListener("xdesk:activate-tool", () => window.activated = true);
  });
  await button("Files").click();
  await files.waitForFunction(() => window.activated);
  assert.equal(await files.evaluate(() => window.transfer), "running");
  assert.equal(page.context().pages().length, 2);
  await files.close();
  await page.bringToFront();

  await page.mouse.move(10, 300);
  await page.waitForFunction(() => document.querySelector("header button").getBoundingClientRect().top < -14);
  const rect = await page.locator("header button").boundingBox();
  await page.mouse.move(rect.x + rect.width / 2, 2);
  await page.waitForFunction(() => document.querySelector("header button").getBoundingClientRect().top === 0);
  for (const [platform, touch, alt, paste, mod] of [
    ["MacIntel", 0, "⌥", "⌘V", "⌘⇧"],
    ["iPad", 5, "⌥", "⌘V", "⌘⇧"],
    ["Win32", 10, "Alt", "Ctrl+V", "Ctrl+Shift+"],
    ["Linux x86_64", 0, "Alt", "Ctrl+V", "Ctrl+Shift+"],
  ]) {
    await page.evaluate(([platform, touch]) => {
      Object.defineProperty(navigator, "platform", { configurable: true, value: platform });
      Object.defineProperty(navigator, "maxTouchPoints", { configurable: true, value: touch });
      window.showShortcutLabels();
    }, [platform, touch]);
    await page.getByText(alt + " + Enter Terminal").waitFor();
    await page.getByText("Press " + paste + " or click").waitFor();
    await page.evaluate(() => window.showTools());
    await button("Shortcut reference").click();
    const help = page.getByText(mod + "H Toggle controls");
    await help.waitFor();
    const text = await help.innerText();
    assert.ok(text.includes(mod + "I or " + mod + "O"));
    assert.equal(text.includes("Three-finger"), touch > 0);
    assert.ok(text.includes((alt === "⌥" ? "⌃⌥D" : "Ctrl+Alt+D") + " Next display"));
    const menuHint = "Select a display or open in a new window";
    assert.equal(await button(menuHint).getAttribute("data-tip"), menuHint);
  }
  await button("Expand tools and quality settings").click();
  const opening = page.waitForEvent("popup");
  await button("Remote terminal").click();
  const terminal = await opening;
  await terminal.waitForURL("http://localhost/?terminal=pc%2F1");
  await terminal.close();
  await page.setViewportSize({ width: 320, height: 260 });
  await page.evaluate(() => window.showDisplays());
  const tabs = page.getByRole("tablist").first();
  const tab = i => tabs.getByRole("tab").nth(i);
  await tab(0).waitFor();
  const badge = tab(1).getByText("V", { exact: true });
  assert.ok(await badge.evaluate(el => parseFloat(getComputedStyle(el).borderRadius) >= el.clientHeight / 2));
  assert.equal(await tab(0).getAttribute("data-tip"), "Display 1 · 2560×1440@60Hz (Primary)");
  assert.equal(await tab(1).getAttribute("data-tip"), "Display 2 · 2560×1440@60Hz (Virtual)");
  assert.equal(await tabs.evaluate(el => getComputedStyle(el).scrollbarWidth), "none");
  assert.ok(await tabs.evaluate(el => el.scrollWidth > el.clientWidth));
  await tab(1).click();
  assert.equal(await tab(1).getAttribute("aria-selected"), "true");
  await page.keyboard.press("Control+Alt+d");
  assert.equal(await tab(2).getAttribute("aria-selected"), "true");
  assert.deepEqual(await page.evaluate(() => sent.slice(-2)), [2, 3]);
  await page.evaluate(() => window.showDisplays(2));
  await tab(2).waitFor();
  assert.equal(await tab(2).getAttribute("aria-selected"), "true");
  await tabs.locator('[aria-selected="true"]').filter({ hasText: "Display 2" }).waitFor({ timeout: 3000 });
  await page.evaluate(() => window.showDisplays(5));
  await tab(4).and(tabs.locator('[aria-selected="true"]')).waitFor();
  assert.ok(await tabs.evaluate(el => el.scrollLeft > 0));
  await page.evaluate(() => window.showDisplays(1, 1));
  await tabs.waitFor({state:"hidden"});
  await page.evaluate(() => window.showPanels());
  const display = page.getByRole("menuitem");
  await display.waitFor();
  assert.ok(await display.evaluate(el => el.scrollWidth <= el.clientWidth && el.getBoundingClientRect().right <= innerWidth));
  const metrics = page.locator("footer button").first();
  assert.equal(await metrics.getAttribute("aria-expanded"), "false");
  await metrics.click();
  await page.locator('footer button[aria-expanded="true"]').waitFor();
  await page.evaluate(() => window.showError());
  await page.locator("footer").waitFor({ state: "hidden" });
  assert.ok(await page.locator("button").evaluateAll(nodes => nodes.length === 2 &&
    nodes.every(el => el.getBoundingClientRect().left >= 0 && el.getBoundingClientRect().right <= innerWidth)));
  console.log("Stream HUD, IME, file window reuse and narrow error layout passed");
} finally {
  await browser.close();
}
