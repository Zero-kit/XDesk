// Run from web/ after npm run build. Requires Playwright with Chromium.
import { APP_VERSION } from "../src/lib/product.ts";
import assert from "node:assert/strict";
import { launchBrowser, productionCSS } from "./ui-fixture.mjs";
import { join } from "node:path";
import { readFileSync } from "node:fs";
import { createElement as h } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";
import { DEFAULT_PREFS } from "../src/lib/prefs.ts";

const logo = "data:image/png;base64," + readFileSync("public/favicon.png").toString("base64");
const css = productionCSS();
const browser = await launchBrowser();
const vite = await createServer({
  server: { middlewareMode: true, hmr: false, ws: false, watch: null },
  optimizeDeps: { noDiscovery: true },
  logLevel: "error",
});
const failures = [];
let checks = 0;
try {
  const page = await browser.newPage({ reducedMotion: "reduce" });
  await page.route("**/*", route => route.abort());
  const load = path => vite.ssrLoadModule("/src/" + path);
  const { AppShell } = await load("components/AppShell.tsx");
  const { DEFAULT_HOST_CONFIG } = await load("lib/prefs.ts");
  const { setLanguage } = await load("i18n/index.ts");
  // Load the virtualizer in SSR mode before stubbing document for translations.
  await load("components/headless/FileBrowserPanel.tsx");
  globalThis.document = { documentElement: {} };
  globalThis.localStorage = { getItem: () => null };
  const name = "EngineeringWorkstationAdministrator1234567";
  const device = {
    id: "work", name, group_name: name, os: "windows", online: true, privacy_active: false, allow_remote_control: true,
    codecs: "h264,h265", resolution: "3840x2160", version: "0.4.0",
  };
  const props = {
    theme: "system", health: { version: APP_VERSION, rttMs: 123 }, serverVersion: APP_VERSION,
    prefs: DEFAULT_PREFS, config: DEFAULT_HOST_CONFIG, user: { id: 1, username: name, is_admin: true },
    device, devices: [device], deviceName: name, deviceOs: "macOS", displays: [], connState: "connected", hostState: "offline",
    draft: {}, winSvc: { installed: true, running: true, supported: true },
    perms: { supported: true, screen_recording: false, accessibility: false },
    signStatus: { supported: true, has_cert: false, app_signed: false, can_sign_app: true, app_path: "/Applications/XDesk.app" },
    adminCfg: null, serverUrl: "https://desk.test", publicHost: "", turnPublicPort: "3478", closeRegAfterSetup: true,
    open: true, visible: true, touchMode: "trackpad", zoomScale: 2, initialTool: "files", connected: true,
    entries: [{ name, path: name, size: 12345678, mod_time: 10000, is_dir: false }], currentPath: "/" + name,
    queue: { tasks: [{ id: 1, state: "queued", source: {}, name, total: 200, bytes: 5 }], finished: () => false },
  };
  const tabs = {
    DevicesPage: "devices", StreamInputPage: "stream-input", LocalHostPage: "local-host",
    OnboardingPage: "guide", AuditLogsPage: "audit", AccountPage: "account",
  };
  const paths = [
    ...Object.keys(tabs).map(tab => "pages/" + tab), "pages/LoginPage", "pages/WorkspacePage", "pages/HeadlessPage",
    "components/auth/SetupNetworkStep", "components/host/MacPermissionsCard",
    "components/TransferTray", "components/headless/FileBrowserPanel",
    "components/stream/StreamHudBar", "components/stream/TouchControlBar",
  ];
  for (const path of paths) {
    const component = path.split("/").at(-1);
    const View = (await load(path + ".tsx"))[component];
    // Render the Windows driver and refresh controls during server-side layout checks.
    if (component === "LocalHostPage") {
      Object.defineProperty(globalThis.navigator, "userAgent", { configurable: true, value: "Windows NT 10.0" });
    }
    // Exercise the HDR row on CI even when Node itself runs on Linux.
    if (component === "StreamInputPage") {
      Object.defineProperty(globalThis.navigator, "platform", { configurable: true, value: "MacIntel" });
      Object.defineProperty(globalThis.navigator, "userAgent", { configurable: true, value: "Macintosh" });
    }
    for (const mode of ["web", "desktop"]) {
      if (mode === "web" && ["LocalHostPage", "MacPermissionsCard"].includes(component)) continue;
      const data = component === "StreamHudBar"
        ? { session: { mode, deviceName: name, connState: "connected" }, display: { displays: [] }, audio: {}, clipboard: {}, input: {}, privacy: {}, quality: {} }
        : { ...props, mode, activeTab: tabs[component] };
      if (component === "LocalHostPage") {
        assert.equal(DEFAULT_HOST_CONFIG.virtual_display, false);
        data.config = { ...DEFAULT_HOST_CONFIG, virtual_display: true, virtual_display_hz: 120 };
      }
      for (const lang of ["en-US", "zh-CN"]) {
        setLanguage(lang);
        const view = h(View, data);
        const panel = component === "SetupNetworkStep" ? h("div", { className: "max-w-md mx-auto p-6" }, view) : view;
        const html = renderToStaticMarkup(data.activeTab ? h(AppShell, data, view) : panel).replaceAll('src="/favicon.png"', 'src="' + logo + '"');
        assert.ok(html, path);
        if (component === "StreamInputPage") {
          assert.equal(html.includes("HDR10"), mode === "desktop");
        }
        if (component === "LocalHostPage") {
          assert.match(html, /VirtualDrivers VDD/);
          assert.match(html, /120 Hz/);
        }
        await page.setContent(`<!doctype html><html lang="${lang}" class="${process.env.XDESK_LAYOUT_DARK === "1" ? "dark" : ""}"><style>${css}</style><body class="text-foreground font-sans antialiased"><div id="root">${html}</div></body></html>`);
        if (lang === "en-US") {
          const hints = await page.locator("[data-tip]").evaluateAll(elements =>
            elements.map(el => [el.dataset.tip, el.dataset.tipKbd].join(" ")).join("\n"));
          assert.doesNotMatch(hints, /\p{Script=Han}/u, path + " English tooltips");
          assert.doesNotMatch((await page.locator("body").innerText()).replaceAll("简体中文", ""), /\p{Script=Han}/u, path);
        }
        const widths = mode === "desktop" ? [900, 1024, 1240] : [320, 360, 375, 390, 412, 480, 640, 768, 820, 1024, 1440];
        // The permissions card can also appear in a narrow pane inside a desktop window.
        if (component === "MacPermissionsCard") widths.unshift(320, 360);
        for (const width of widths) {
          const showCodecSettings = component === "StreamInputPage" && mode === "desktop" && width === 1024;
          if (component === "StreamInputPage") {
            await page.locator(".settings-page details").first().evaluate((el, show) => { el.open = show; }, showCodecSettings || width === 360);
          }
          await page.setViewportSize({ width, height: showCodecSettings ? 984 : width < 640 ? 740 : 620 });
          if (component === "LoginPage" && width === 320) {
            const fields = page.locator("form input[autocomplete]");
            assert.equal(await fields.count(), 2);
            assert.ok(await fields.evaluateAll(inputs => {
              const canvas = document.createElement("canvas").getContext("2d");
              return inputs.every(input => {
                const style = getComputedStyle(input, "::placeholder");
                canvas.font = style.fontSize + " " + style.fontFamily;
                const field = getComputedStyle(input);
                const room = input.clientWidth - parseFloat(field.paddingLeft) - parseFloat(field.paddingRight);
                return input.placeholder && canvas.measureText(input.placeholder).width <= room;
              });
            }), lang + " credential hints must fit beside the password reveal button");
          }
          if (process.env.XDESK_LAYOUT_OUTPUT && [390, 1024].includes(width)) {
            const file = `${component}-${mode}-${lang}-${width}.png`;
            await page.screenshot({ path: join(process.env.XDESK_LAYOUT_OUTPUT, file) });
          }
          const overflow = await page.evaluate(() => {
            const errors = [];
            for (const button of document.querySelectorAll("button")) {
              if (!button.getClientRects().length) continue;
              const label = button.innerText.trim();
              const iconOnly = (!label && button.querySelector("svg")) || /^[⌘↑↓⌫?]$/.test(label);
              if (iconOnly && (!button.dataset.tip?.trim() || !button.getAttribute("aria-label")?.trim())) {
                errors.push("Missing icon hint or label: " + button.outerHTML.slice(0, 160));
              }
            }
            for (const el of document.querySelectorAll("body, body *")) {
              if (!el.clientWidth || !el.innerText || el.matches("option, .sr-only")) continue;
              if (el.matches(".device-actions button .truncate") && el.scrollWidth > el.clientWidth + 2) {
                errors.push("Clipped connection action: " + el.innerText);
              }
              // Dynamic names may be ellipsized. Navigation and touch tools intentionally scroll.
              const clipped = el.scrollWidth > el.clientWidth + 2 &&
                !el.matches(".truncate, .overflow-x-auto, [class*=line-clamp]") &&
                getComputedStyle(el).overflowX !== "scroll";
              const tall = el.matches("button, label, [role=tab]") && el.scrollHeight > el.clientHeight + 3;
              if (clipped || tall) errors.push(el.tagName + " " + el.innerText.slice(0, 50));
            }
            return errors;
          });
          checks++;
          if (overflow.length) failures.push({ component, mode, lang, width, overflow });
        }
      }
    }
    if (component === "StreamInputPage") delete globalThis.navigator.platform;
    if (component === "LocalHostPage" || component === "StreamInputPage") delete globalThis.navigator.userAgent;
  }
} finally {
  delete globalThis.document;
  delete globalThis.localStorage;
  await vite.close();
  await browser.close();
}
assert.deepEqual(failures, []);
console.log(`Passed ${checks} layout checks.`);
