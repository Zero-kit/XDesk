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
    import { ConfirmDialog, Select, StreamOverlayContext } from "./src/components/ui";
    import { TransferTray } from "./src/components/TransferTray";
    import { DeviceCard } from "./src/components/devices/DeviceCard";
    import { useMicPassthrough } from "./src/hooks/useMicPassthrough";

    import { DisplaysMenu } from "./src/components/stream/StreamHudMenus";
    import { StreamMetricsOverlay } from "./src/components/stream/StreamMetricsOverlay";
    import { CommandPalette } from "./src/components/CommandPalette";
    import { StreamInputPage } from "./src/pages/StreamInputPage";
    import { LocalHostPage } from "./src/pages/LocalHostPage";
    import { DEFAULT_HOST_CONFIG, DEFAULT_PREFS } from "./src/lib/prefs";
    import { StreamHudBar } from "./src/components/stream/StreamHudBar";
    import { StreamStageOverlay } from "./src/components/stream/StreamStageOverlay";
    import { TouchControlBar } from "./src/components/stream/TouchControlBar";
    import { openToolWindow } from "./src/lib/toolWindow";
    import { useStreamDisplays } from "./src/hooks/useStreamDisplays";
    import { readDisplayEvent } from "./src/lib/displayProtocol";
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
    window.showDisplays = (active = 1, count = 5, os = "", hidden = [], busy = "", virtualOnly = false) => root.render(<StreamHudBar
      deviceOs={os} displayBusy={busy} onExtendDisplay={mode => sent.push(["extend", mode ?? null])}
      onDisplayMode={(...mode) => sent.push(mode)}
      onRemoveDisplay={id => sent.push(["remove", id])}
      onOpenDisplayWindow={id => sent.push(["detach", id])}
      hiddenDisplayIds={new Set(hidden)} onStopViewing={id => sent.push(["stop", id])}
      onResumeViewing={id => sent.push(["resume", id])}
      displays={Array.from({ length: count }, (_, i) => ({
        id: i + 1, name: "Display " + (i + 1), is_main: i === 0, is_virtual: os === "windows" ? virtualOnly || i > 0 : i === 1,
        managed: os === "windows" && (virtualOnly || i > 0), removable: os === "windows" && (virtualOnly || i > 0),
        width: 2560, height: 1440, refresh_rate: 60, modes: i>0 ? [{width:1920,height:1080,refresh_rate:144},{width:2560,height:1440,refresh_rate:60}] : undefined,
      }))}
      activeDisplayId={active} onSelectDisplay={id => sent.push(id)} connState="connected" />);
    function DisplaySessionFixture() {
      const session = useStreamDisplays({
        mode: "web", device: {id:"display-session", name:"Fixture", os:"windows"}, options: {}, viewOnly: false,
        connState: "connected", sendCtrl: raw => (sent.push(JSON.parse(raw)), true),
        showToast: () => {}, onDisconnect: () => {},
      });
      window.receiveDisplaySnapshot = (displays, active_id) =>
        session.onDisplayEvent(readDisplayEvent({type:"displays.list", displays, active_id}));
      window.resetDisplaySession = session.resetDisplays;
      return <output data-testid="display-session">{session.displays.length}/{session.activeDisplayId}</output>;
    }
    window.showDisplaySession = () => root.render(<DisplaySessionFixture />);
    window.showTools = () => root.render(<StreamHudBar displays={[{id:1,name:"Display 1"},{id:2,name:"Display 2"}]} activeDisplayId={1} connState="connected"
      onOpenTool={tool => openToolWindow("web", {id:"pc/1",name:"Demo"}, tool)} />);
    window.showPanels = () => root.render(<>
      <DisplaysMenu displays={[{id:1, name:"Display".repeat(60), is_main:true, is_virtual:true,
        width:3840, height:2160, refresh_rate:120}]} />
      <StreamMetricsOverlay stats={{fps:120, rttMs:1234, videoKbps:65000}}
        fpsCap={120} fpsHistory={[]} expanded={false} />
    </>);
    window.showHost = () => root.render(<LocalHostPage config={DEFAULT_HOST_CONFIG} draft={{}} setDraft={() => {}} svcBusy={false} setSvcBusy={() => {}} />);
    window.showError = () => root.render(<StreamStageOverlay connState="error" connError={"x".repeat(500)} />);
    function OverlayFixture() {
      const [open, setOpen] = useState(false);
      const [value, setValue] = useState("1");
      return <StreamOverlayContext.Provider value>
        <section id="fullscreen-stage">
          <button onClick={() => document.querySelector("#fullscreen-stage").requestFullscreen()}>Full screen</button>
          <button onClick={() => setOpen(true)}>Show confirmation</button>
          <Select aria-label="Transfer limit" value={value} onValueChange={setValue}
            options={[{value:"1", label:"1 MB/s"}, {value:"2", label:"2 MB/s"}]} />
          <ConfirmDialog open={open} title="Confirm display removal" danger confirmOnEnter
            onCancel={() => setOpen(false)} onConfirm={() => { sent.push("confirmed"); setOpen(false); }} />
        </section>
      </StreamOverlayContext.Provider>;
    }
    window.showOverlayFixture = () => root.render(<OverlayFixture />);
    function MicrophoneFixture() {
      const mic = useMicPassthrough({ connState:"connected", sendCtrl:() => true, showToast:() => {} });
      return <button onClick={mic.toggleMic}>Request microphone</button>;
    }
    window.showMicrophoneFixture = () => {
      Object.defineProperty(navigator.mediaDevices, "getUserMedia", {
        configurable: true, value: () => new Promise(resolve => { window.allowMicrophone = resolve; }),
      });
      root.render(<MicrophoneFixture />);
    };
    window.hideFixture = () => root.render(null);
    window.showTransferAndConnectControls = () => {
      const queue = {
        tasks: [{ id: "sample", name: "sample.txt", state: "completed", bytes: 1, total: 1, source: { file: {} } }],
        limit: 1, finished: () => true, setRate: () => {},
      };
      root.render(<>
        <DeviceCard device={{ id: "pc", name: "Sample PC", os: "windows", codecs: "H264", online: true, allow_remote_control: true }}
          index={0} mode="web" localDeviceId="" onlineCount={1} onRegisterEl={() => {}} />
        <div id="floating-tray"><StreamOverlayContext.Provider value><TransferTray queue={queue} /></StreamOverlayContext.Provider></div>
        <div id="docked-tray"><TransferTray queue={queue} docked /></div>
      </>);
    };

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
    await page.locator("kbd").filter({ hasText: alt + " ↵" }).waitFor();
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
  await page.evaluate(() => window.showDisplays(1, 1, "windows"));
  await tab(0).waitFor();
  await button("Add wireless display").click();
  const createMenu = page.getByRole("menu");
  await createMenu.getByRole("menuitem", {name:"Use host defaults", exact:true}).click();
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), ["extend", null]);
  await page.setViewportSize({width: 1000,height: 650});
  await page.evaluate(() => window.showDisplays(2, 2, "windows"));
  await button("Add wireless display").click();
  await createMenu.getByRole("menuitem", {name:"2560×1440 @ 60 Hz"}).waitFor();
  assert.equal(await createMenu.getByRole("menuitem", {name:"1920×1080 @ 144 Hz"}).count(), 0);
  await createMenu.getByRole("button", {name:"More resolutions"}).click();
  await createMenu.getByRole("menuitem", {name:"1920×1080 @ 144 Hz"}).click();
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), ["extend", {width:1920,height:1080,refresh_rate:144}]);
  // Pointer movement below the tear-off threshold still selects the tab.
  await page.evaluate(() => window.showDisplays(1, 2, "windows"));
  const secondLabel = tab(1).getByText("Display 2", {exact:true});
  let origin = await secondLabel.boundingBox();
  await page.mouse.move(origin.x + origin.width / 2, origin.y + origin.height / 2);
  await page.mouse.down();
  await page.mouse.move(origin.x + origin.width / 2, origin.y + origin.height / 2 + 28);
  await page.mouse.up();
  assert.equal(await page.evaluate(() => sent.at(-1)), 2);
  origin = await secondLabel.boundingBox();
  await page.mouse.move(origin.x + origin.width / 2, origin.y + origin.height / 2);
  await page.mouse.down();
  await page.mouse.move(origin.x + origin.width / 2, origin.y + origin.height / 2 + 72);
  await page.getByText("Release to open in a new window", {exact:true}).waitFor();
  await page.mouse.up();
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), ["detach",2]);
  await page.getByText("Release to open in a new window", {exact:true}).waitFor({state:"hidden"});
  await page.evaluate(() => window.showDisplays(2,2,"windows"));
  const menuLabel = "Select a display or open in a new window";
  await button(menuLabel).click();
  const currentMode = page.getByRole("menuitemradio", {name:"2560×1440 @ 60 Hz"});
  assert.equal(await currentMode.getAttribute("aria-checked"), "true");
  await page.getByRole("menuitemradio", {name:"1920×1080 @ 144 Hz"}).click();
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), [2, 1920, 1080, 144]);
  await button(menuLabel).click();
  await page.getByRole("menuitem",{name:"Stop viewing active display",exact:true}).click();
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), ["stop",2]);
  await page.evaluate(() => window.showDisplays(1,2,"windows",[2]));
  await tab(1).waitFor({state:"hidden"});
  const hiddenMenu = button(menuLabel + " · 1 hidden displays");
  await hiddenMenu.click();
  await page.getByRole("menuitem",{name:/Resume viewing.*Display 2/}).click();
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), ["resume",2]);

  await page.evaluate(() => window.showDisplays(1,2,"windows"));
  const close = button("Remove Display 2?");
  assert.equal(await button("Remove Display 1?").count(), 0);
  await tab(0).hover();
  await close.waitFor({state:"hidden"});
  await tab(1).hover();
  await close.waitFor();
  await close.click();
  const dialog = page.getByRole("dialog");
  await dialog.getByText("Remove Display 2?", {exact:true}).waitFor();
  await page.keyboard.press("Escape");
  await dialog.waitFor({state:"hidden"});
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), ["resume",2]);

  await tab(1).click({button:"right"});
  assert.equal(await tab(0).getAttribute("aria-selected"), "true");
  await page.getByRole("menuitem", {name:"Stop viewing this display", exact:true}).click();
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), ["stop",2]);
  await tab(1).click({button:"right"});
  await page.getByRole("menuitem", {name:"Remove display", exact:true}).click();
  await dialog.getByText("Remove Display 2?", {exact:true}).waitFor();
  await dialog.getByRole("button", {name:"Remove display", exact:true}).evaluate(el => new Promise(resolve => {
    if (!el.disabled) return resolve();
    const observer = new MutationObserver(() => { if (!el.disabled) { observer.disconnect(); resolve(); } });
    observer.observe(el, {attributes:true, attributeFilter:["disabled"]});
  }));
  await dialog.getByRole("button", {name:"Cancel", exact:true}).press("Enter");
  await dialog.waitFor({state:"hidden"});
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), ["stop", 2]);
  await tab(1).click({button:"right"});
  await page.getByRole("menuitem", {name:"Remove display", exact:true}).click();
  const confirmRemoval = dialog.getByRole("button", {name:"Remove display", exact:true});
  await confirmRemoval.click();
  await dialog.waitFor({state:"hidden"});
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), ["remove", 2]);

  await page.evaluate(() => window.showDisplays(1,1,"windows",[],"",true));
  await tab(0).waitFor();
  assert.equal(await button("Remove Display 1?").count(), 0);
  await tab(0).click({button:"right"});
  assert.equal(await page.getByRole("menuitem", {name:"Remove display", exact:true}).count(), 0);
  await page.keyboard.press("Escape");

  await page.evaluate(() => window.showDisplays(2,2,"windows",[],"Applying display mode…"));
  assert.ok(await button("Applying display mode…").isDisabled());
  await button(menuLabel).click();
  await page.getByRole("menu").getByRole("status").waitFor();
  assert.equal(await page.getByRole("menuitemradio").count(), 0);
  await page.keyboard.press("Escape");
  await page.evaluate(() => window.showDisplays(2, 5, "windows"));
  await tab(4).waitFor();
  await button("Add wireless display").waitFor({state:"hidden"});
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
  await page.evaluate(() => {
    Object.defineProperty(navigator, "platform", {value: "Win32"});
    window.driver = "missing";
    window.installs = 0;
    window.__TAURI_INTERNALS__ = {invoke: async cmd => {
      if (cmd === "get_windows_service_status") return {installed:true, running:true, supported:true};
      if (cmd === "virtual_driver_status") return window.driver;
      if (cmd === "install_virtual_driver") {
        window.installs++;
        await new Promise(resolve => { window.completeInstall = resolve; });
        window.driver = "ready";
      }
      return null;
    }};
    window.showHost();
  });
  await button("Install driver").click();
  await page.waitForFunction(() => !!window.completeInstall);
  const reopenHost = async () => {
    await page.evaluate(() => window.showError());
    await page.getByText("VirtualDrivers VDD 26.12.3").waitFor({state:"hidden"});
    await page.evaluate(() => window.showHost());
  };
  await reopenHost();
  await page.getByText("VirtualDrivers VDD 26.12.3").waitFor();
  assert.equal(await button("Install driver").count(), 0);
  await page.evaluate(() => window.completeInstall());
  await button("Installed").waitFor();
  await reopenHost();
  await page.getByText(/Driver staged and service running/).waitFor();
  assert.ok(await button("Installed").isDisabled());
  assert.equal(await page.evaluate(() => window.installs), 1);
  await page.evaluate(() => { window.driver = null; });
  await reopenHost();
  await page.getByText(/Could not read the Windows driver store/).waitFor();
  await page.evaluate(() => { window.driver = "ready"; });
  await button("Retry").click();
  await button("Installed").waitFor();
  await page.evaluate(() => { sent.length = 0; window.showDisplaySession(); });
  const displaySession = page.getByTestId("display-session");
  await displaySession.waitFor();
  const inventory = [{id: 1, is_main: true}, {id: 2}];
  const snapshot = id => page.evaluate(([displays, activeId]) => window.receiveDisplaySnapshot(displays, activeId), [inventory, id]);
  await snapshot(1);
  await page.waitForFunction(() => document.querySelector('[data-testid="display-session"]').textContent === "2/1");
  await snapshot(2);
  await page.waitForFunction(() => document.querySelector('[data-testid="display-session"]').textContent === "2/2");
  await page.evaluate(() => window.resetDisplaySession());
  await page.waitForFunction(() => document.querySelector('[data-testid="display-session"]').textContent === "0/");
  await snapshot(1);
  await page.waitForFunction(() => sent.some(packet => packet.type === "display.select" && packet.display_id === 2));
  await page.evaluate(() => window.receiveDisplaySnapshot(null, 1));
  await page.waitForFunction(() => document.querySelector('[data-testid="display-session"]').textContent === "0/");
  console.log("Display session restores its confirmed screen and clears an empty legacy snapshot");
  console.log("Windows driver status across navigation and retry passed");
  console.log("Stream HUD, IME, file window reuse and narrow error layout passed");
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.evaluate(() => window.showOverlayFixture());
  await button("Full screen").click();
  await page.waitForFunction(() => document.fullscreenElement?.id === "fullscreen-stage");
  await button("Show confirmation").click();
  await page.locator("#fullscreen-stage").getByRole("dialog").waitFor();
  await dialog.evaluate(el => Promise.all(el.getAnimations().map(animation => animation.finished)));
  const alignment = await dialog.evaluate(el => {
    const box = el.getBoundingClientRect();
    const stage = document.fullscreenElement.getBoundingClientRect();
    return {
      dx: box.x + box.width / 2 - stage.x - stage.width / 2,
      dy: box.y + box.height / 2 - stage.y - stage.height / 2,
    };
  });
  assert.ok(Math.abs(alignment.dx) < 2 && Math.abs(alignment.dy) < 2, JSON.stringify(alignment));
  await dialog.getByRole("button", {name:"Cancel", exact:true}).press("Enter");
  await dialog.waitFor({state:"hidden"});
  assert.notEqual(await page.evaluate(() => sent.at(-1)), "confirmed");
  await page.getByRole("combobox", {name:"Transfer limit"}).click();
  await page.locator("#fullscreen-stage").getByRole("option", {name:"2 MB/s"}).click();
  await page.evaluate(() => document.exitFullscreen());

  await page.evaluate(() => window.showMicrophoneFixture());
  await button("Request microphone").click();
  await page.waitForFunction(() => typeof window.allowMicrophone === "function");
  await page.evaluate(() => window.hideFixture());
  await button("Request microphone").waitFor({state:"detached"});
  await page.evaluate(() => {
    window.stoppedMicrophone = false;
    window.allowMicrophone({getTracks: () => [{stop: () => { window.stoppedMicrophone = true; }}]});
  });
  await page.waitForFunction(() => window.stoppedMicrophone);
  console.log("Fullscreen overlays, Cancel keyboard activation and late microphone permission passed");

  await page.evaluate(() => window.showTransferAndConnectControls());
  const splitButton = page.locator(".device-connect-menu");
  await splitButton.waitFor();
  const borders = await splitButton.evaluate(el => {
    const style = getComputedStyle(el);
    return [style.borderLeftColor, style.borderTopColor, style.borderRightColor, style.borderBottomColor];
  });
  const floating = page.locator("#floating-tray").getByRole("combobox");
  const docked = page.locator("#docked-tray").getByRole("combobox");
  const floatingColor = await floating.evaluate(el => getComputedStyle(el).color);
  const dockedColor = await docked.evaluate(el => getComputedStyle(el).color);
  await floating.click();
  const popupColor = await page.getByRole("listbox").evaluate(el => getComputedStyle(el).color);
  assert.deepEqual(
    { dividerOnly: borders[0] !== borders[1] && borders.slice(1).every(color => color === "rgba(0, 0, 0, 0)"),
      floatingMatchesPopup: floatingColor === popupColor, dockedStaysLight: dockedColor !== popupColor },
    { dividerOnly: true, floatingMatchesPopup: true, dockedStaysLight: true },
    JSON.stringify({ borders, floatingColor, dockedColor, popupColor }),
  );
} finally {
  await browser.close();
}
