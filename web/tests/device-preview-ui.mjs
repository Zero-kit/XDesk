// Isolated device wall, synthetic visibility and HTTP responses. No desktop capture.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { build } from "esbuild";

const { chromium } = createRequire(import.meta.url)("playwright");
const fixture = await build({
  bundle: true, write: false, jsx: "automatic",
  define: { "process.env.NODE_ENV": '"production"', "import.meta.env": "{}" },
  stdin: { resolveDir: process.cwd(), loader: "jsx", contents: `
    import { useState } from "react";
    import { createRoot } from "react-dom/client";
    import { setStoredToken } from "./src/lib/api";
    import { DevicesPage } from "./src/pages/DevicesPage";
    import { useDeviceList } from "./src/hooks/useDeviceList";
    import { CommandPalette } from "./src/components/CommandPalette";
    import { setLanguage } from "./src/i18n";
    setLanguage("en-US");
    setStoredToken("fixture");

    const local = { id: "local", name: "Local only", group_name: "Hidden group", os: "linux", online: true, privacy_active: false, allow_remote_control: true, codecs: "" };
    const devices = [
      local,
      { ...local, id: "offline", name: "Unavailable", group_name: "", online: false },
      ...Array.from({ length: 7 }, (_, i) => ({
        ...local, group_name: "Office", id: "remote-" + i, name: "Workstation " + i,
        gpu: "Radeon " + i, os: "darwin arm64",
      })),
      { ...local, id: "phone", name: "Phone", os: "Android 14", group_name: "Mobile" },
    ];
    function Fixture() {
      const [open, toggle] = useState(false);
      const [list, change] = useState(devices);
      window.deviceList = useDeviceList();
      window.togglePalette = toggle;
      window.changeDevices = enabled => change(devices.map(d => ({ ...d, allow_remote_control: enabled })));
      const connect = (device, watch) => { window.connected = [device.id, watch]; };
      return <>
        <DevicesPage mode="desktop" localDeviceId="local" devices={list} onConnect={connect} />
        <CommandPalette open={open} mode="desktop" localDeviceId="local" devices={list}
          onClose={() => toggle(false)} onConnectDevice={connect} onOpenTool={() => {}} />
      </>;
    }
    createRoot(document.getElementById("root")).render(<Fixture />);
  ` },
});
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage({ locale: "en-US" });
  page.setDefaultTimeout(4000);
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await page.route("**/*", route => route.fulfill({ contentType: "text/html", body: "<div id='root'></div>" }));
  await page.goto("http://localhost/");
  await page.evaluate(() => {
    window.previewCalls = [];
    window.pending = new Map();
    window.intersections = 0;
    window.revoked = [];
    const revoke = URL.revokeObjectURL;
    URL.revokeObjectURL = url => { revoked.push(url); revoke(url); };
    window.IntersectionObserver = class {
      constructor(onChange) {
        this.onChange = onChange;
        window.intersections++;
      }
      observe(target) {
        this.onChange([{ target, isIntersecting: true }]);
      }
      unobserve() {}
      disconnect() {}
    };
    window.fetch = (url, { signal }) => new Promise((resolve, reject) => {
      const id = new URL(url).pathname.split("/")[3];
      previewCalls.push([id, url.includes("refresh=1")]);
      signal.addEventListener("abort", () => { pending.delete(id); reject(signal.reason); });
      pending.set(id, ok => {
        pending.delete(id);
        resolve(ok ? new Response(new Blob(["fixture"])) : new Response(null, { status: 204 }));
      });
    });
    window.setBackground = value => {
      Object.defineProperty(document, "hidden", { configurable: true, value });
      document.dispatchEvent(new Event("visibilitychange"));
    };
  });
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => pending.size === 4);
  assert.equal(await page.getByText("Hidden group").count(), 0);
  assert.equal(await page.locator('[data-preview-id="phone"] .preview-refresh').count(), 0);
  assert.equal(await page.evaluate(() => previewCalls.length), 4);
  const button = i => page.locator('[data-preview-id="remote-' + i + '"] .preview-refresh');
  await button(6).click();
  await button(5).click();
  assert.ok(await button(6).isDisabled() && await button(5).isDisabled());
  await page.evaluate(() => pending.get("remote-0")(true));
  await page.waitForFunction(() => pending.has("remote-6"));
  assert.deepEqual(await page.evaluate(() => previewCalls[4]), ["remote-6", true]);
  await page.evaluate(() => pending.get("remote-1")(true));
  await page.waitForFunction(() => pending.has("remote-5"));
  await page.evaluate(() => setBackground(true));
  assert.equal(await page.evaluate(() => pending.size), 0);
  await page.evaluate(() => setBackground(false));
  await page.waitForFunction(() => pending.size === 4);
  await page.evaluate(() => { for (const finish of [...pending.values()]) finish(true); });
  await page.waitForFunction(() => pending.size === 1);
  await page.evaluate(() => { for (const finish of [...pending.values()]) finish(true); });
  await page.waitForFunction(() => document.querySelectorAll("article img").length === 7);
  const calls = await page.evaluate(() => previewCalls.length);
  const search = page.getByRole("searchbox");
  await search.fill("Radeon 2");
  assert.equal(await page.locator("article").count(), 1);
  await search.fill("macOS");
  assert.equal(await page.locator("article").count(), 7);
  await search.fill("");
  assert.equal(await page.evaluate(() => previewCalls.length), calls);
  assert.equal(await page.evaluate(() => intersections), 1);
  await button(2).click();
  await page.evaluate(() => pending.get("remote-2")(false));
  await page.locator('[data-preview-id="remote-2"] img').waitFor({ state: "detached" });
  assert.equal(await page.evaluate(() => revoked.length), 1);
  await page.evaluate(() => togglePalette(true));
  const query = page.getByRole("combobox");
  await query.waitFor();
  assert.match(await page.getByRole("option", { selected: true }).innerText(), /Workstation 0/);
  await query.press("ArrowUp");
  assert.match(await page.getByRole("option", { selected: true }).innerText(), /Phone/);
  await query.press("Control+Enter");
  await query.dispatchEvent("keydown", { key: "Enter", isComposing: true });
  assert.equal(await page.evaluate(() => window.connected), undefined);
  await query.fill("remote-3");
  await query.press("Enter");
  assert.deepEqual(await page.evaluate(() => window.connected), ["remote-3", false]);
  await page.evaluate(() => {
    setBackground(true);
    const now = performance.now.bind(performance);
    performance.now = () => now() + 21_000;
    setBackground(false);
  });
  await page.waitForFunction(() => revoked.length === 7 && pending.size === 4);
  // Revocation is synchronous. React commits the affected cards separately.
  await page.locator("article img").first().waitFor({ state: "detached" });
  assert.equal(await page.locator("article img").count(), 0);
  await page.evaluate(() => [...pending.values()][0](true));
  await page.waitForFunction(() => document.querySelectorAll("article img").length === 1);
  await page.evaluate(() => changeDevices(false));
  await page.waitForFunction(() => revoked.length === 8 && pending.size === 0);
  assert.equal(await page.locator("article img").count(), 0);
  // A slow request plus a burst should yield only one trailing read.
  await page.evaluate(() => {
    window.reads = [];
    window.fetch = () => new Promise(resolve => reads.push(devices => resolve(Response.json({ devices }))));
    for (let n = 0; n < 50; n++) void deviceList.refreshDevices();
    deviceList.hidePreview("protected");
    reads[0]([{ id: "protected", privacy_active: false }]);
  });
  await page.waitForFunction(() => deviceList.devices[0]?.privacy_active === true);
  assert.equal(await page.evaluate(() => reads.length), 2);
  await page.evaluate(() => {
    window.snapshot = deviceList.devices;
    reads[1]([{ id: "protected", privacy_active: true }]);
  });
  await page.waitForFunction(() => deviceList.deviceListStatus === "ready");
  await page.evaluate(() => {
    void deviceList.refreshDevices();
    deviceList.resetDevices();
    void deviceList.refreshDevices();
    reads[3]([{ id: "next-account" }]);
    reads[2]([{ id: "old-account" }]);
  });
  await page.waitForFunction(() => deviceList.devices[0]?.id === "next-account");
  await page.evaluate(() => {
    window.snapshot = deviceList.devices;
    const done = deviceList.refreshDevices();
    reads[4]([{ id: "next-account" }]);
    return done;
  });
  assert.equal(await page.evaluate(() => snapshot === deviceList.devices), true);
  assert.deepEqual(errors, []);
  console.log("Verified preview concurrency, cancellation, cache, mobile sharing, search and command palette.");
} finally {
  await browser.close();
}
