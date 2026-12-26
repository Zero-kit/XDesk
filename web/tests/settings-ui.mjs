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
    import { LocalHostPage } from "./src/pages/LocalHostPage";
    import { AccountPage } from "./src/pages/AccountPage";
    import { AppShell } from "./src/components/AppShell";
    import { AuditLogsPage } from "./src/pages/AuditLogsPage";
    import { CommandPalette } from "./src/components/CommandPalette";
    import { LoginPage } from "./src/pages/LoginPage";
    import { DeviceCard } from "./src/components/devices/DeviceCard";
    import { UpdatePolicyContext } from "./src/hooks/useUpdatePolicies";
    import { StreamInputPage } from "./src/pages/StreamInputPage";
    import { DEFAULT_PREFS, DEFAULT_HOST_CONFIG } from "./src/lib/prefs";
    import { setLanguage } from "./src/i18n";
    setLanguage("en-US");
    window.releaseChecks = [];
    window.policyChecks = 0;
    window.__TAURI_INTERNALS__ = { invoke: async (cmd, args) => {
      if (cmd === "get_port_forward_policy_status") {
        window.policyChecks++;
        return { state: "inactive" };
      }
      if (cmd === "check_update") {
        window.releaseChecks.push(args.preview);
        return { tag_name: "v0.6.1", assets: [] };
      }
      if (cmd === "get_windows_service_status") return { installed: true, running: true };
      if (cmd === "steam_games") return [{ name: "Demo".repeat(50), kind: "steam", target: "123" }];
      return null;
    } };
    function Fixture() {
      const [hostVisible, setHostVisible] = useState(true);
      const [draft, setDraft] = useState({});
      const [svcBusy, setSvcBusy] = useState(false);
      const [palette, setPalette] = useState(false);
      window.showHostSettings = setHostVisible;
      window.showPalette = () => setPalette(true);
      return <>
      <LoginPage mode="desktop" health={null} theme="system" onLoginIntent={() => {}} onServerUrlChange={async () => {}} />
      {hostVisible && <div className="settings-page"><LocalHostPage config={DEFAULT_HOST_CONFIG} hostRunning
        onChange={() => {}} draft={draft} setDraft={setDraft} svcBusy={svcBusy} setSvcBusy={setSvcBusy} /></div>}
      <div id="audit"><AuditLogsPage /></div>
      <CommandPalette open={palette} onClose={() => setPalette(false)} devices={[]}
        mode="desktop" onOpenTool={() => {}} onConnectDevice={() => {}} />
      <DeviceCard device={{ id: "1", name: "Remote", os: "darwin", codecs: "h264", online: true, privacy_active: false, allow_remote_control: true }}
        mode="desktop" onRegisterEl={() => {}} />
      </>;
    }
    function Channels() {
      const [tab, setTab] = useState("account");
      const [channel, select] = useState("stable");
      window.setChannelTab = setTab;
      const local = { device_id: "local", effective_update_channel: "stable", update_channel_locked: false };
      return <UpdatePolicyContext.Provider value={{ local, channel, select, snapshot: { account_update_channel: "stable", local_device_id: "local", devices: [local] } }}>
        <AppShell mode="desktop" activeTab={tab} onTabChange={setTab} theme="system" devices={[]}>
        {tab === "account" && <AccountPage user={{ id: "1", username: "Tester" }} onLogout={() => {}} />}
      </AppShell></UpdatePolicyContext.Provider>;
    }
    function VideoSettings() {
      const [prefs, setPrefs] = useState(DEFAULT_PREFS);
      return <StreamInputPage mode={location.search === "?web" ? "web" : "desktop"} prefs={prefs} onChange={setPrefs}/>;
    }
    createRoot(document.querySelector("#root")).render(["?web", "?video"].includes(location.search) ? <VideoSettings/> : location.search ? <Channels /> : <Fixture />);
  ` },
});
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  for (const hasTouch of [false, true]) {
    const page = await browser.newPage({
      hasTouch, reducedMotion: "reduce", userAgent: "Windows NT 10.0", viewport: { width: 1100, height: 800 },
    });
    page.setDefaultTimeout(3000);
    await page.route("**/*", route => {
      const url = new URL(route.request().url());
      if (url.pathname === "/api/health") return route.fulfill({ json: {
        status: "ok", initialized: true, registration_open: true, version: "fixture",
      } });
      if (url.pathname === "/api/auth/sessions") return route.fulfill({ json: { sessions: [], current_session_id: "" } });
      if (url.pathname === "/api/audit-logs") {
        return route.fulfill({ json: { logs: [
          { id: 1, created_at: Math.floor(Date.now() / 1000), device_id: "host-a", device_name: "Alpha Device",
            source_device: "", action: "session.start", remote_ip: "", detail: "Alpha event" },
          { id: 2, created_at: 1, device_id: "host-b", device_name: "Beta Device",
            source_device: "", action: "session.start", remote_ip: "", detail: "Beta event" },
        ] } });
      }
      return route.fulfill({ contentType: "text/html", body:
        `<!doctype html><html lang="en"><style>${css}</style><body><div id="root"></div></body></html>` });
    });
    await page.goto("http://localhost/");
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    const password = page.getByLabel("Password", { exact: true });
    const show = page.getByRole("button", { name: "Show password" });
    await password.fill("fixture-secret");
    await show.click();
    assert.equal(await password.getAttribute("type"), "text");
    await page.getByRole("button", { name: "Hide password" }).click();
    assert.equal(await password.getAttribute("type"), "password");
    assert.equal(await password.inputValue(), "fixture-secret");
    assert.equal(await show.getAttribute("type"), "button");
    await page.evaluate(() => window.showPalette());
    const shortcuts = page.locator("kbd");
    await shortcuts.first().waitFor();
    assert.deepEqual(await shortcuts.allTextContents(), ["Esc"]);
    await page.keyboard.press("Escape");
    await shortcuts.first().waitFor({ state: "detached" });
    const audit = page.locator("#audit");
    const timeRange = audit.getByRole("combobox", { name: "Time range" });
    const deviceFilter = audit.getByRole("combobox", { name: "Filter by device" });
    assert.equal(await audit.locator(".audit-list [role=combobox]").count(), 0);
    await audit.locator('span[data-tip="Beta event"]').waitFor();
    await deviceFilter.click();
    await page.getByRole("option", { name: "Beta Device" }).click();
    await audit.locator('span[data-tip="Alpha event"]').waitFor({ state: "detached" });
    await audit.getByRole("button", { name: "Refresh", exact: true }).click();
    await page.waitForFunction(() => !document.querySelector("#audit button:has(svg.lucide-refresh-cw)").disabled);
    assert.equal(await audit.locator('span[data-tip="Alpha event"]').count(), 0, "Refresh must preserve device filter");
    await audit.getByRole("searchbox").fill("session.start");
    await audit.locator('span[data-tip="Beta event"]').waitFor();
    await timeRange.click();
    await page.getByRole("option", { name: "24h" }).click();
    await audit.locator('span[data-tip="Beta event"]').waitFor({ state: "detached" });
    const edit = page.getByRole("button", { name: "Custom server address" });
    const address = page.locator("input[type=url]");
    await edit.click();
    assert.ok(await address.evaluate(el => document.activeElement === el));
    await address.fill("https://cancel.invalid");
    await address.press("Escape");
    await edit.click();
    assert.notEqual(await address.inputValue(), "https://cancel.invalid");
    await address.fill("https://save.invalid/");
    await address.press("Enter");
    await address.waitFor({ state: "detached" });
    assert.equal(await page.evaluate(() => localStorage.getItem("xdesk_custom_server_url")), "https://save.invalid");
    assert.equal((await page.locator("button[type=submit]").boundingBox()).height, 40);
    const forward = page.getByRole("tab", { name: "Port forwarding" });
    assert.equal(await page.evaluate(() => window.policyChecks), 0);
    await forward.click();
    await page.waitForFunction(() => window.policyChecks === 1);
    await page.getByRole("tab", { name: "Application launcher" }).click();
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    assert.equal(await page.evaluate(() => window.policyChecks), 1);
    const controls = page.getByLabel("Item type").locator("..").locator("input,select,button");
    const heights = await controls.evaluateAll(els => els.map(e => e.offsetHeight));
    assert.deepEqual(heights, Array(6).fill(hasTouch ? 40 : 36));
    const refresh = page.getByRole("button", { name: "Refresh preview" });
    assert.equal(await refresh.evaluate(el => getComputedStyle(el).opacity), hasTouch ? "1" : "0");
    await refresh.focus();
    await refresh.evaluate(el => Promise.all(el.getAnimations().map(a => a.finished)));
    assert.equal(await refresh.evaluate(el => getComputedStyle(el).opacity), "1");
    await page.getByRole("button", { name: "Scan Steam" }).click();
    await page.getByRole("checkbox", { name: /Demo/ }).check();
    const add = page.getByRole("button", { name: "Add selected games (1)" });
    await page.setViewportSize({ width: 320, height: 740 });
    await add.waitFor();
    assert.ok(await add.evaluate(el => el.getBoundingClientRect().right <= innerWidth));
    await add.click();
    const warning = page.getByText(/Service changes pending/);
    await warning.waitFor();
    await page.evaluate(() => window.showHostSettings(false));
    await warning.waitFor({ state: "detached" });
    await page.evaluate(() => window.showHostSettings(true));
    await warning.waitFor();
    await page.evaluate(() => document.querySelector(".settings-page").scrollIntoView());
    const bar = await warning.locator("..").boundingBox();
    assert.ok(bar.y >= 0 && bar.y + bar.height <= 740 && bar.x + bar.width <= 320);
    await page.getByRole("button", { name: "Discard changes" }).click();
    await warning.waitFor({state:"detached"});
    await page.goto("http://localhost/?channels");
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    const channels = page.getByRole("radiogroup", { name: "This device’s channel" });
    const stable = channels.getByRole("radio", { name: "Stable" });
    const preview = channels.getByRole("radio", { name: "Preview" });
    await stable.waitFor();
    const palette = page.getByRole("dialog").getByRole("combobox");
    await page.evaluate(() => {
      for (const detail of [{ shiftKey: true }, { repeat: true }, { isComposing: true }]) {
        window.dispatchEvent(new KeyboardEvent("keydown", { key: "k", ctrlKey: true, ...detail }));
      }
    });
    assert.equal(await palette.count(), 0);
    await page.keyboard.press("Control+k");
    await palette.waitFor();
    await palette.dispatchEvent("keydown", { key: "Escape", isComposing: true });
    assert.ok(await palette.isVisible());
    await page.keyboard.press("Escape");
    await palette.waitFor({ state: "detached" });
    await page.waitForFunction(() => window.releaseChecks.length === 1);
    assert.equal(await stable.getAttribute("aria-checked"), "true");
    await preview.click();
    await page.waitForFunction(() => window.releaseChecks.at(-1) === true);
    assert.equal(await preview.getAttribute("aria-checked"), "true");
    assert.equal(await page.evaluate(() => localStorage.getItem("xdesk_update_channel")), "preview");
    assert.equal(await page.locator("aside").getByRole("combobox", { name: "This device’s channel" }).count(), 0);

    await page.setViewportSize({ width: 1024, height: 760 });
    await page.evaluate(() => window.setChannelTab("devices"));
    await channels.waitFor({ state: "detached" });
    await page.locator("aside").getByRole("button", { name: "Preview", exact: true }).click();
    await channels.waitFor();
    await stable.click();
    await page.waitForFunction(() => window.releaseChecks.at(-1) === false);
    assert.equal(await stable.getAttribute("aria-checked"), "true");
    assert.equal(await page.locator("aside").getByRole("button", { name: "Preview", exact: true }).count(), 0);
    for (const mode of ["web", "video"]) {
      await page.goto("http://localhost/?" + mode);
      await page.evaluate(() => {
        Object.defineProperty(navigator, "platform", { value: "MacIntel" });
        Object.defineProperty(navigator, "userAgent", { value: "Macintosh" });
      });
      await page.addScriptTag({ content: fixture.outputFiles[0].text });
      const choose = name => page.getByRole("radio", { name }).click();
      const hdr = page.getByRole("switch", { name: /HDR10/ });
      await page.getByRole("radio", { name: "AV1" }).waitFor();
      if (mode === "web") {
        assert.equal(await hdr.count(), 0);
        continue;
      }
      await hdr.click();
      assert.equal(await hdr.getAttribute("aria-checked"), "true");
      if (!hasTouch && process.env.XDESK_CODEC_SHOT) {
        await page.setViewportSize({ width: 960, height: 1040 });
        await page.screenshot({ path: process.env.XDESK_CODEC_SHOT });
      }
      for (const [incompatible, compatible] of [["AV1", "H.265"], [/4:4:4/, /4:2:0/], ["TURN relay", "WS relay"]]) {
        await choose(incompatible);
        assert.ok(await hdr.isDisabled());
        assert.equal(await hdr.getAttribute("aria-checked"), "false");
        await choose(compatible);
        assert.equal(await hdr.getAttribute("aria-checked"), "true");
      }
    }
    await page.close();
  }
  console.log("Desktop settings, touch controls, launcher interactions and update channel navigation passed.");
} finally {
  await browser.close();
}
