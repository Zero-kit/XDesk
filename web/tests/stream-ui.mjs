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
    import { useState } from "react";
    import { DisplaysMenu } from "./src/components/stream/StreamHudMenus";
    import { StreamMetricsOverlay } from "./src/components/stream/StreamMetricsOverlay";
    import { StreamHudBar } from "./src/components/stream/StreamHudBar";
    import { StreamStageOverlay } from "./src/components/stream/StreamStageOverlay";
    import { TouchControlBar } from "./src/components/stream/TouchControlBar";
    import { RemoteFileBrowser } from "./src/components/stream/RemoteFileBrowser";
    import { setLanguage } from "./src/i18n";
    setLanguage("en-US");
    window.sent = [];
    function Fixture() {
      const [open, setOpen] = useState(false);
      return <div onDrop={() => sent.push("stage")}>
        <StreamHudBar hudCollapsed displays={[]} />
        <TouchControlBar visible zoomScale={1} sendCtrl={msg => sent.push(JSON.parse(msg))} />
        <button onClick={() => setOpen(true)}>Files</button>
        <RemoteFileBrowser open={open} currentPath="/work" entries={[]} deviceOs="darwin"
          onClose={() => setOpen(false)}
          onUploadToDir={(files, dir) => sent.push([dir, ...Array.from(files, f => f.name)])} />
      </div>;
    }
    const root = createRoot(document.querySelector("#root"));
    root.render(<Fixture />);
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
  await page.route("**/*", route => route.fulfill({ contentType: "text/html", body:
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

  await button("Files").click();
  const dialog = page.getByRole("dialog");
  await button("New folder").click();
  await page.keyboard.press("Escape");
  await dialog.waitFor();
  assert.equal(await dialog.getByRole("textbox").count(), 0);
  const dataTransfer = await page.evaluateHandle(() => {
    const data = new DataTransfer();
    data.items.add(new File(["sample"], "test.txt"));
    return data;
  });
  await dialog.dispatchEvent("dragover", { dataTransfer });
  await page.getByText("Drop to upload here").waitFor();
  await dialog.dispatchEvent("drop", { dataTransfer });
  assert.deepEqual(await page.evaluate(() => sent.filter(x => Array.isArray(x) || x === "stage")), [["/work", "test.txt"]]);
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });

  await page.mouse.move(10, 300);
  await page.waitForFunction(() => document.querySelector("header button").getBoundingClientRect().top < -14);
  const rect = await page.locator("header button").boundingBox();
  await page.mouse.move(rect.x + rect.width / 2, 2);
  await page.waitForFunction(() => document.querySelector("header button").getBoundingClientRect().top === 0);
  await page.setViewportSize({ width: 320, height: 260 });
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
  console.log("Stream HUD, IME, file dialog and narrow error layout passed");
} finally {
  await browser.close();
}
