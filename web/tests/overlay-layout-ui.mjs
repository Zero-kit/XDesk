// Requires the production CSS and the same Playwright setup as tooltip-ui.mjs.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { readdirSync, readFileSync } from "node:fs";
import { build } from "esbuild";

const { chromium } = createRequire(import.meta.url)("playwright");
const assets = "../server/internal/webui/dist/assets/";
const css = readFileSync(assets + readdirSync(assets).find(name => /^index-.*\.css$/.test(name)), "utf8");
const fixture = await build({
  bundle: true,
  write: false,
  jsx: "automatic",
  define: { "process.env.NODE_ENV": '"production"', "import.meta.env": "{}" },
  stdin: {
    resolveDir: process.cwd(),
    loader: "jsx",
    contents: `
      import { createRoot } from "react-dom/client";
      import { ActiveForwards } from "./src/components/ActiveForwards";
      import { DeviceDetailsDialog } from "./src/components/devices/DeviceDialog";
      import { StreamMetricsOverlay } from "./src/components/stream/StreamMetricsOverlay";
      import { ConfirmDialog } from "./src/components/ui";
      import { UpdateModal } from "./src/components/UpdateModal";
      import { SetupNetworkStep } from "./src/components/auth/SetupNetworkStep";
      import { StreamInputPage } from "./src/pages/StreamInputPage";
      import { DEFAULT_PREFS } from "./src/lib/prefs";
      import { setLanguage } from "./src/i18n";
      setLanguage("en-US");
      localStorage.setItem("xdesk.metrics.mode", "full");
      const root = createRoot(document.getElementById("root"));
      const long = "Long content to exercise vertical scrolling. ".repeat(70);
      const rules = Array.from({length: 15}, (_, i) => ({
        id: "rule-" + i, device_id: "host", listening: true, local_port: 6000 + i, target_host: "", target_port: 80,
      }));
      window.show = kind => root.render({
        metrics: <StreamMetricsOverlay expanded transportMode="p2p" stats={{ rttMs: 2, packetLoss: 0, fps: 60, videoKbps: 2500 }}
          codecNote="Fell back to H.264" fpsHistory={[]} mediaBytes={0} rates={{}} audioOn={false}
          hostPipeline="VideoToolbox" abrEnabled appliedQuality={null} ceilingQuality="balanced" smartMouse="absolute"
          videoWidth={1280} videoHeight={720} onToggleExpanded={() => {}} />,
        settings: <div style={{ width: 370 }}>
          <StreamInputPage mode="desktop" prefs={DEFAULT_PREFS} onChange={() => {}} />
        </div>,
        setup: <div style={{ width: 150 }}>
          <SetupNetworkStep serverUrl="https://desk.test" publicHost="" turnPublicPort="" />
        </div>,
        details: <DeviceDetailsDialog device={{ id: "host", name: "Desktop", os: "darwin", notes: long }} onClose={() => {}} />,
        confirm: <ConfirmDialog open title="Confirm action" description={long} onCancel={() => {}} onConfirm={() => {}} />,
        update: <UpdateModal update={{ showUpdate: true, channel: "preview", setShowUpdate() {},
          updateInfo: { currentVersion: "0.6.3", latestVersion: "0.6.4", releaseUrl: "https://example.test", notes: long, hasUpdate: true },
          handleSilentUpdate() {} }} />,
        forwards: <header id="wrapped-toolbar" style={{position:"relative", height:96}}>
          <ActiveForwards devices={[]} status={{ rules, error: "offline", refresh: async () => {} }} />
          <button style={{position:"absolute", right:0, bottom:0}}>Wrapped action</button>
        </header>,
      }[kind]);
    `,
  },
});

const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage({ locale: "en-US", viewport: { width: 360, height: 240 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(4000);
  await page.route("**/*", route => route.fulfill({
    contentType: "text/html",
    body: `<!doctype html><style>${css}</style><div id="root"></div>`,
  }));
  await page.goto("http://localhost/");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.evaluate(() => window.show("metrics"));
  const pipeline = page.getByText("VideoToolbox", { exact: true });
  await pipeline.waitFor();
  assert.deepEqual(await pipeline.evaluate(el => [
    getComputedStyle(el.previousElementSibling).textAlign, getComputedStyle(el).textAlign,
  ]), ["start", "right"]);

  await page.setViewportSize({ width: 640, height: 580 });
  await page.evaluate(() => window.show("settings"));
  const mouseModes = page.getByRole("radiogroup", { name: "Smart mouse mode" });
  await mouseModes.waitFor();
  assert.ok(await mouseModes.evaluate(control => {
    const row = control.parentElement.parentElement;
    return row.firstElementChild.getBoundingClientRect().width >= 100 &&
      row.scrollWidth <= row.clientWidth;
  }), "Settings labels and options must fit a narrow desktop pane");

  await page.setViewportSize({ width: 360, height: 240 });
  await page.evaluate(() => window.show("setup"));
  const finishSetup = page.getByRole("button", { name: "Finish setup and continue" });
  await finishSetup.waitFor();
  assert.ok(await finishSetup.evaluate(el => {
    const range = document.createRange();
    range.selectNodeContents(el);
    return range.getClientRects().length > 1 &&
      el.getBoundingClientRect().height > 36 && el.scrollHeight <= el.clientHeight;
  }), "The setup submit button must grow to fit a wrapped label");

  const dialog = page.getByRole("dialog");
  for (const [kind, action] of [["details", /^Close$/], ["confirm", /^Confirm$/], ["update", /^Update now$/i]]) {
    await page.evaluate(kind => window.show(kind), kind);
    const button = dialog.getByRole("button", { name: action });
    await button.waitFor();
    const position = await button.boundingBox();
    assert.ok(position.y >= 0 && position.y + position.height <= 240, kind + " footer must fit without scrolling");
    assert.ok(await dialog.evaluate(el => Array.from(el.children).some(child =>
      getComputedStyle(child).overflowY === "auto" && child.scrollHeight > child.clientHeight
    )), kind + " body must be independently scrollable");
    await page.evaluate(() => window.show("none"));
    await dialog.waitFor({ state: "detached" });
  }
  await page.evaluate(() => window.show("forwards"));
  await page.getByRole("button", { name: /Port forwarding/ }).click();
  await dialog.waitFor();
  const panel = await dialog.boundingBox();
  assert.ok(panel.y + panel.height <= 240, JSON.stringify({
    panel,
    computed: await dialog.evaluate(el => [el.style.cssText, getComputedStyle(el).maxHeight, el.offsetParent?.id]),
  }));
  const toolbar = await page.locator("#wrapped-toolbar").boundingBox();
  assert.ok(panel.y >= toolbar.y + toolbar.height, "The popup must open below the wrapped toolbar");
  await dialog.getByRole("button", { name: "Close", exact: true }).waitFor();
  assert.ok(await dialog.getByRole("list").evaluate(el => el.scrollHeight > el.clientHeight));
  await page.locator("#wrapped-toolbar").evaluate(el => { el.style.height = "120px"; });
  await page.waitForFunction(() => {
    const header = document.getElementById("wrapped-toolbar");
    const popup = header.querySelector('[role="dialog"]').getBoundingClientRect();
    return popup.top >= header.getBoundingClientRect().bottom && popup.bottom <= innerHeight;
  });
  console.log("Verified metric alignment, narrow settings and independently scrolling dialogs at 360 × 240.");
} finally {
  await browser.close();
}
