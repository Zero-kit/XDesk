// Run after npm run build with the same Playwright setup as i18n-layout.mjs.
import assert from "node:assert/strict";
import { buildFixture, launchBrowser, productionCSS } from "./ui-fixture.mjs";

const css = productionCSS();
const fixture = await buildFixture(`
    import { createRoot } from "react-dom/client";
    import { useState } from "react";
    import { LocalHostPage } from "./src/pages/LocalHostPage";
    import { AccountPage } from "./src/pages/AccountPage";
    import { AppShell } from "./src/components/AppShell";
    import { PageBoundary } from "./src/components/PageBoundary";
    import { AuditLogsPage } from "./src/pages/AuditLogsPage";
    import { CommandPalette } from "./src/components/CommandPalette";
    import { LoginPage } from "./src/pages/LoginPage";
    import { SetupNetworkStep } from "./src/components/auth/SetupNetworkStep";
    import { OnboardingPage } from "./src/pages/OnboardingPage";
    import { DeviceCard } from "./src/components/devices/DeviceCard";
    import { UpdatePolicyContext } from "./src/hooks/useUpdatePolicies";
    import { StreamInputPage } from "./src/pages/StreamInputPage";
    import { DEFAULT_PREFS, DEFAULT_HOST_CONFIG } from "./src/lib/prefs";
    import { setLanguage } from "./src/i18n";
    setLanguage("en-US");
    window.releaseChecks = [];
    window.logsFolder = "C:/Users/" + "LongDirectory".repeat(20) + "/XDesk/logs";
    window.policyChecks = 0;
    window.startupChecks = [];
    window.launchTests = [];
    window.__TAURI_INTERNALS__ = { invoke: async (cmd, args) => {
      if (cmd === window.deniedAction) throw new Error("denied");
      if (cmd === "diagnose_https_certificate" && args.url === "https://cancel.invalid") return "AB".repeat(32);
      if (cmd === "open_log_dir") return window.logsFolder;
      if (cmd === "sync_auto_start") window.startupChecks.push(args.retry);
      if (cmd === "test_launcher") {
        window.launchTests.push(args.index);
        window.launchTest = Promise.withResolvers();
        return window.launchTest.promise;
      }
      if (cmd === "get_port_forward_policy_status") {
        window.policyChecks++;
        return { state: "inactive" };
      }
      if (cmd === "check_update") {
        window.releaseChecks.push(args.preview);
        return { tag_name: "v0.6.1", assets: [] };
      }
      if (cmd === "steam_games") return [{ name: "Demo".repeat(50), kind: "steam", target: "123" }];
      return null;
    } };
    function Fixture() {
      const [hostVisible, setHostVisible] = useState(true);
      const [draft, setDraft] = useState({});
      const [svcBusy, setSvcBusy] = useState(false);
      const [autoStart, setAutoStart] = useState(DEFAULT_HOST_CONFIG.auto_start);
      const [palette, setPalette] = useState(false);
      window.showHostSettings = setHostVisible;
      window.showPalette = () => setPalette(true);
      return <>
      <LoginPage mode="desktop" health={null} checkingHealth theme="system" onLoginIntent={() => {}} onServerUrlChange={async () => {}} />
      {hostVisible && <div className="settings-page"><LocalHostPage config={{...DEFAULT_HOST_CONFIG, allow_remote_control:true, auto_start:autoStart,
        launchers: [{kind:"steam", name:"Installed game", target:"456"}]}} hostState="online" winSvc={{ installed:true, running:true, supported:true }}
        onChange={next => {
          if (autoStart === next.auto_start) return;
          setAutoStart(next.auto_start);
          window.startupSave = Promise.withResolvers();
          return window.startupSave.promise;
        }} draft={draft} setDraft={setDraft} svcBusy={svcBusy} setSvcBusy={setSvcBusy} /></div>}
      <div id="audit"><AuditLogsPage /></div>
      <CommandPalette open={palette} onClose={() => setPalette(false)} devices={[]}
        mode="desktop" onOpenTool={() => {}} onConnectDevice={() => {}} />
      <DeviceCard device={{ id: "1", name: "Remote", os: "darwin", codecs: "h264", online: true, privacy_active: false, allow_remote_control: true }}
        mode="desktop" onRegisterEl={() => {}} />
      </>;
    }
    function Channels() {
      const accountOnly = location.search === "?account-only";
      const [tab, setTab] = useState("account");
      const [channel, select] = useState("stable");
      window.setChannelTab = setTab;
      const local = accountOnly ? undefined : { device_id: "local", effective_update_channel: "stable", update_channel_locked: false };
      return <UpdatePolicyContext.Provider value={{ local, channel, select, snapshot: { account_update_channel: "stable", local_device_id: local?.device_id, devices: local ? [local] : [] } }}>
        <AppShell mode={accountOnly ? "web" : "desktop"} activeTab={tab} onTabChange={setTab} theme="system" devices={[]}>
        {tab === "account" && <AccountPage user={{ id: "1", username: "Tester" }} onLogout={() => {}} />}
      </AppShell></UpdatePolicyContext.Provider>;
    }
    function VideoSettings() {
      const [prefs, setPrefs] = useState(DEFAULT_PREFS);
      return <StreamInputPage mode={location.search === "?web" ? "web" : "desktop"} prefs={prefs} onChange={setPrefs}/>;
    }
    const root = createRoot(document.querySelector("#root"));
    window.showSetupError = () => root.render(<SetupNetworkStep serverUrl="https://desk.test" publicHost="" turnPublicPort="3478" error={"E".repeat(300)} />);
    window.showGuide = () => root.render(<OnboardingPage mode="desktop" />);
    function RecoverablePage() {
      if (window.fixturePageFailed) throw new Error("Fixture page failed");
      return <p>Page recovered</p>;
    }
    window.showRecoverablePage = () => {
      window.fixturePageFailed = true;
      root.render(<PageBoundary><RecoverablePage /></PageBoundary>);
    };
    root.render(["?web", "?video"].includes(location.search) ? <VideoSettings/> : location.search ? <Channels /> : <Fixture />);
  `);
const browser = await launchBrowser();
try {
  for (const hasTouch of [false, true]) {
    const page = await browser.newPage({
      hasTouch, reducedMotion: "reduce", userAgent: "Windows NT 10.0", viewport: { width: 1100, height: 800 },
    });
    page.setDefaultTimeout(3000);
    await page.route("**/*", route => {
      const url = new URL(route.request().url());
      if (url.hostname === "cancel.invalid") return route.abort();
      if (url.pathname === "/api/health") return route.fulfill({ json: {
        status: "ok", initialized: true, registration_open: true, version: "fixture",
      } });
      if (url.pathname === "/api/auth/sessions") return route.fulfill({ json: { sessions: [], current_session_id: "" } });
      if (url.pathname === "/api/audit-logs") {
        return route.fulfill({ json: { logs: [
          { id: 1, created_at: Math.floor(Date.now() / 1000), device_id: "host-a", device_name: "Alpha Device",
            source_device: "", action: "device.long.audit.event.without.spaces", remote_ip: "", detail: "Alpha event" },
          { id: 2, created_at: 1, device_id: "host-b", device_name: "Beta Device",
            source_device: "", action: "session.start", remote_ip: "", detail: "Beta event" },
        ] } });
      }
      return route.fulfill({ contentType: "text/html", body:
        `<!doctype html><html lang="en"><style>${css}</style><body><div id="root"></div></body></html>` });
    });
    await page.goto("http://localhost/");
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    const startup = page.getByRole("switch", { name: "Start in background at login" });
    await page.waitForFunction(() => window.startupChecks.length === 1);
    await startup.click();
    assert.ok(await startup.isDisabled());
    await page.waitForFunction(() => window.startupSave);
    assert.deepEqual(await page.evaluate(() => window.startupChecks), [false]);
    await page.evaluate(() => window.startupSave.resolve(true));
    await startup.and(page.locator(":enabled")).waitFor();
    const password = page.getByLabel("Password", { exact: true });
    const show = page.getByRole("button", { name: "Show password" });
    await password.fill("fixture-secret");
    const fieldRect = await password.boundingBox();
    const showRect = await show.boundingBox();
    assert.ok(showRect.y > fieldRect.y && showRect.y + showRect.height < fieldRect.y + fieldRect.height);
    assert.ok(showRect.x + showRect.width < fieldRect.x + fieldRect.width);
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
    const eventName = audit.getByText("device.long.audit.event.without.spaces", { exact: true });
    for (const [width, rows] of [[320, 4], [720, 2], [900, 2], [1100, 1]]) {
      await page.setViewportSize({ width, height: 800 });
      await eventName.scrollIntoViewIfNeeded();
      assert.ok(await eventName.evaluate(el => el.clientWidth >= el.scrollWidth && el.clientHeight >= el.scrollHeight));
      assert.equal(await audit.locator(".audit-toolbar").evaluate(el => {
        const centers = Array.from(el.children, c => {
          const box = c.getBoundingClientRect();
          return Math.round(box.y + box.height / 2);
        });
        return new Set(centers).size;
      }), rows, "Audit controls should wrap in groups at " + width);
    }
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
    assert.equal(await page.getByText("Skip HTTPS certificate verification").count(), 0);
    const label = "I verified the fingerprint and trust this certificate";
    assert.equal(await page.getByRole("switch", { name: label }).count(), 0);
    await address.press("Enter");
    const toggle = page.getByRole("switch", { name: label });
    assert.equal(await toggle.getAttribute("aria-checked"), "false");
    await page.getByText(label, { exact: true }).click();
    assert.equal(await toggle.getAttribute("aria-checked"), "true");
    await toggle.click();
    assert.equal(await toggle.getAttribute("aria-checked"), "false");
    await address.press("Escape");
    await edit.click();
    assert.notEqual(await address.inputValue(), "https://cancel.invalid");
    await address.fill("https://save.invalid/");
    await address.press("Enter");
    await address.waitFor({ state: "detached" });
    assert.equal(await page.evaluate(() => localStorage.getItem("xdesk_custom_server_url")), "https://save.invalid");
    assert.equal((await page.locator("button[type=submit]").boundingBox()).height, 40);
    await page.setViewportSize({ width: 320, height: 740 });
    await page.getByRole("button", { name: "Open logs folder" }).click();
    const logResult = page.getByText(await page.evaluate(() => "Opened " + window.logsFolder), { exact: true });
    assert.ok(await logResult.evaluate(el => el.scrollWidth <= el.clientWidth && el.getBoundingClientRect().right <= innerWidth),
      "Diagnostics should wrap long folder paths without horizontal scrolling");
    assert.equal(await logResult.getAttribute("role"), "status");
    const successColor = await logResult.evaluate(el => getComputedStyle(el).color);
    await page.evaluate(() => {
      window.deniedAction = "open_log_dir";
      document.execCommand = () => false;
      Object.defineProperty(navigator, "clipboard", { value: {
        writeText: async () => {
          if (window.deniedAction === "copy") throw new Error("denied");
          window.copied = true;
        },
      } });
    });
    await page.getByRole("button", { name: "Open logs folder" }).click();
    const folderError = page.getByRole("alert").filter({ hasText: /Cannot access the local folder/ });
    const errorColor = await folderError.evaluate(el => getComputedStyle(el).color);
    assert.notEqual(errorColor, successColor);
    const copyDiagnostics = page.getByRole("button", { name: "Copy diagnostics" });
    await page.evaluate(cmd => window.deniedAction = cmd, hasTouch ? "read_recent_host_log" : "copy");
    await copyDiagnostics.click();
    const copyError = page.getByRole("alert").filter({ hasText: "Copy failed" });
    assert.equal(await copyError.evaluate(el => getComputedStyle(el).color), errorColor);
    assert.equal(await page.evaluate(() => !!window.copied), false);
    await page.evaluate(() => window.deniedAction = "");
    await copyDiagnostics.click();
    await page.getByRole("status").filter({ hasText: /Copied redacted diagnostics/ }).waitFor();
    await copyError.waitFor({ state: "hidden" });
    await page.setViewportSize({ width: 1100, height: 800 });
    const forward = page.getByRole("tab", { name: "Port forwarding" });
    assert.equal(await page.evaluate(() => window.policyChecks), 0);
    await forward.click();
    await page.waitForFunction(() => window.policyChecks === 1);
    await page.getByRole("tab", { name: "Application launcher" }).click();
    const testLauncher = page.getByRole("button", { name: "Test", exact: true });
    await testLauncher.evaluate(el => { el.click(); el.click(); });
    assert.ok(await testLauncher.isDisabled());
    assert.deepEqual(await page.evaluate(() => window.launchTests), [0]);
    await page.evaluate(() => window.launchTest.resolve());
    await testLauncher.and(page.locator(":enabled")).waitFor();
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    assert.equal(await page.evaluate(() => window.policyChecks), 1);
    const controls = page.getByLabel("Item type").locator("..").locator("input,select,button");
    const heights = await controls.evaluateAll(els => els.map(e => e.offsetHeight));
    assert.deepEqual(heights, Array(5).fill(hasTouch ? 40 : 36));
    const scan = page.getByRole("button", { name: "Scan Steam" });
    const scanRect = await scan.boundingBox();
    assert.equal(scanRect.height, hasTouch ? 40 : 36);
    assert.ok(scanRect.y + scanRect.height < (await controls.first().boundingBox()).y);
    const refresh = page.getByRole("button", { name: "Refresh preview" });
    assert.equal(await refresh.evaluate(el => getComputedStyle(el).opacity), hasTouch ? "1" : "0");
    await page.locator("article button:has(+ .preview-refresh)").focus();
    await page.keyboard.press("Tab");
    assert.ok(await refresh.evaluate(el => el.matches(":focus-visible")));
    await refresh.evaluate(el => Promise.all(el.getAnimations().map(a => a.finished)));
    assert.equal(await refresh.evaluate(el => getComputedStyle(el).opacity), "1");
    await scan.click();
    await page.getByRole("checkbox", { name: /Demo/ }).check();
    const add = page.getByRole("button", { name: "Add selected games (1)" });
    await page.setViewportSize({ width: 320, height: 740 });
    await add.waitFor();
    assert.ok(await add.evaluate(el => el.getBoundingClientRect().right <= innerWidth));
    await add.click();
    const editor = page.locator(".launcher-editor");
    const longTarget = "C:\\Program Files\\" + "LongDirectory\\".repeat(12) + "Example.exe";
    await editor.getByLabel("Display name").fill("Example");
    await editor.getByLabel("Launch target").fill(longTarget);
    await editor.getByRole("button", { name: "Add", exact: true }).click();
    const displayedPath = editor.getByText(longTarget, { exact: true });
    await displayedPath.waitFor();
    assert.ok(await displayedPath.evaluate(el => el.scrollWidth > el.clientWidth && el.dataset.tip === el.textContent));
    assert.ok(await editor.evaluate(el => el.scrollWidth <= el.clientWidth));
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
    await page.evaluate(() => window.showSetupError());
    const setupError = page.getByRole("alert").filter({ hasText: "E".repeat(300) });
    assert.ok(await setupError.evaluate(el => el.scrollWidth <= el.clientWidth));
    await page.evaluate(() => {
      window.deniedAction = "reset_native_stream_hint";
      window.showGuide();
    });
    const reset = page.getByRole("button", { name: "Reset the first-stream hint" });
    await reset.click();
    await page.getByRole("alert").filter({ hasText: "Could not reset" }).waitFor();
    await page.evaluate(() => window.deniedAction = "");
    await reset.click();
    await page.getByRole("status").filter({ hasText: "The hint will appear" }).waitFor();
    const channels = page.getByRole("radiogroup", { name: "This device’s channel" });
    const assertChannelSpacing = async () => {
      const group = page.getByRole("radiogroup", { name: "Account default channel" });
      const gaps = await group.evaluate(el => {
        const card = el.closest("section");
        const box = card.getBoundingClientRect();
        const content = [...card.children].flatMap(row => [...row.children].map(child => child.getBoundingClientRect()));
        return [Math.min(...content.map(rect => rect.top)) - box.top, box.bottom - Math.max(...content.map(rect => rect.bottom))];
      });
      assert.ok(gaps.every(px => px >= 15 && px <= 21), "Unexpected update card padding " + gaps);
    };
    await page.goto("http://localhost/?account-only");
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    await assertChannelSpacing();
    assert.equal(await channels.count(), 0);
    const mobileLabel = page.locator('nav button[aria-current="page"] span:visible');
    assert.ok(await mobileLabel.evaluate(el => {
      const size = el.style.fontSize;
      try {
        el.style.fontSize = "36px";
        return el.scrollWidth > el.clientWidth && getComputedStyle(el).textOverflow === "ellipsis" &&
          el.clientWidth <= el.parentElement.clientWidth;
      } finally {
        el.style.fontSize = size;
      }
    }), "Oversized mobile labels should stay inside their own tab");
    await page.goto("http://localhost/?channels");
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    const stable = channels.getByRole("radio", { name: "Stable" });
    const preview = channels.getByRole("radio", { name: "Preview" });
    await stable.waitFor();
    await assertChannelSpacing();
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
    const follow = page.getByRole("button", { name: "Follow account", exact: true });
    await follow.waitFor();
    await assertChannelSpacing();
    assert.ok(await follow.evaluate(el => el.getBoundingClientRect().right <= el.closest("section").getBoundingClientRect().right));
    assert.equal(await page.evaluate(() => localStorage.getItem("xdesk_update_channel")), "preview");
    assert.equal(await page.locator("aside").getByRole("combobox", { name: "This device’s channel" }).count(), 0);

    await page.setViewportSize({ width: 1024, height: 760 });
    await assertChannelSpacing();
    await page.evaluate(() => window.setChannelTab("devices"));
    await channels.waitFor({ state: "detached" });
    await page.locator("aside").getByRole("button", { name: "Preview", exact: true }).click();
    await channels.waitFor();
    if (hasTouch) await follow.tap();
    else await stable.click();
    await follow.waitFor({ state: "detached" });
    await page.waitForFunction(() => window.releaseChecks.at(-1) === false);
    assert.equal(await stable.getAttribute("aria-checked"), "true");
    assert.equal(await page.locator("aside").getByRole("button", { name: "Preview", exact: true }).count(), 0);
    for (const [mode, platform, userAgent, hasHDR] of [
      ["web", "Win32", "Windows NT 10.0", false],
      ["web", "MacIntel", "Macintosh", false],
      ["video", "Linux x86_64", "Linux", false],
      ["video", "Win32", "Windows NT 10.0", true],
      ["video", "MacIntel", "Macintosh", true],
    ]) {
      await page.goto("http://localhost/?" + mode);
      await page.evaluate(({ platform, userAgent }) => {
        Object.defineProperty(navigator, "platform", { value: platform });
        Object.defineProperty(navigator, "userAgent", { value: userAgent });
      }, { platform, userAgent });
      await page.addScriptTag({ content: fixture.outputFiles[0].text });
      const choose = name => page.getByRole("radio", { name }).click();
      const hdr = page.getByRole("switch", { name: /HDR10/ });
      const advanced = page.locator("summary").filter({ hasText: "Advanced video settings" });
      await advanced.waitFor();
      assert.equal(await page.getByRole("radio", { name: "AV1" }).count(), 0);
      for (const [name, limits] of [["Office", "60 FPS · 15 Mbps"], ["Slow network", "30 FPS · 2 Mbps"], ["Gaming", "120 FPS · 35 Mbps"]]) {
        const option = page.getByRole("button", { name: new RegExp("^" + name) });
        await option.click();
        await advanced.getByText("Limits " + limits, {exact:true}).waitFor();
        assert.equal(await option.getAttribute("aria-pressed"), "true");
      }
      await advanced.click();
      await page.getByRole("radio", { name: "AV1" }).waitFor();
      if (!hasHDR) {
        assert.equal(await hdr.count(), 0);
        continue;
      }
      assert.equal(await hdr.getAttribute("aria-checked"), "false");
      await hdr.click();
      assert.equal(await hdr.getAttribute("aria-checked"), "true");
      if (!hasTouch && platform === "Win32" && process.env.XDESK_CODEC_SHOT) {
        await page.setViewportSize({ width: 960, height: 1040 });
        await page.screenshot({ path: process.env.XDESK_CODEC_SHOT });
      }
      for (const [incompatible, compatible] of [["AV1", "H.265"], ["H.264", "H.265"], [/4:4:4/, /4:2:0/], ["TURN relay", "WS relay"]]) {
        await choose(incompatible);
        assert.ok(await hdr.isDisabled());
        assert.equal(await hdr.getAttribute("aria-checked"), "false");
        await choose(compatible);
        assert.equal(await hdr.getAttribute("aria-checked"), "true");
      }
    }
    await page.evaluate(() => window.showRecoverablePage());
    const pageError = page.getByRole("alert").filter({ hasText: "This page could not be displayed." });
    await pageError.waitFor();
    await pageError.getByRole("button", { name: "Reload page" }).waitFor();
    await page.evaluate(() => { window.fixturePageFailed = false; });
    await pageError.getByRole("button", { name: "Retry", exact: true }).click();
    await page.getByText("Page recovered", { exact: true }).waitFor();
    await page.close();
  }
  console.log("Desktop settings, touch controls, launcher interactions and update channel navigation passed.");
} finally {
  await browser.close();
}
