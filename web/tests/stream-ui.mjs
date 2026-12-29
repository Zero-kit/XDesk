// Run after npm run build with the same Playwright setup as i18n-layout.mjs.
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { once } from "node:events";
import { readFileSync } from "node:fs";
import { buildFixture, launchBrowser, productionCSS } from "./ui-fixture.mjs";

const css = productionCSS();
const fixture = await buildFixture(`
    import { createRoot } from "react-dom/client";
    import { useState } from "react";
    import { ConfirmDialog, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, Select, StreamOverlayContext } from "./src/components/ui";
    import { TransferTray } from "./src/components/TransferTray";
    import { DeviceCard } from "./src/components/devices/DeviceCard";
    import { captureStageScreenshot, sendClipboardImagePayload } from "./src/lib/streamImages";
    import { useStreamPaste } from "./src/hooks/useStreamPaste";
    import { usePrivacyBlackout } from "./src/hooks/usePrivacyBlackout";
    import { dispatchControlMessage, isViewOnlyControlMessage } from "./src/lib/streamControl";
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
    import { remoteTools } from "./src/lib/remoteTools";
    import { useStreamDisplays } from "./src/hooks/useStreamDisplays";
    import { readDisplayEvent } from "./src/lib/displayProtocol";
    import { setLanguage, tr } from "./src/i18n";
    setLanguage("en-US");
    window.isViewOnlyControlMessage = isViewOnlyControlMessage;
    window.sent = [];
    function Fixture() {
      const sendCtrl = msg => { sent.push(JSON.parse(msg)); return true; };
      const paste = useStreamPaste(sendCtrl, () => {}, new Map(), {current:""});
      window.pasteAck = (id, ok) => dispatchControlMessage(JSON.stringify({type:"clipboard.ack",paste_id:id,ok}),
        {viewOnlyRef:{current:false}, onPasteAck:paste.onPasteAck});
      return <div>
        <StreamHudBar
          session={{
            hudCollapsed: true,
          }}
          display={{
            displays: [],
          }}
          audio={{}}
          clipboard={{}}
          input={{}}
          quality={{}}
          privacy={{}}
        />
        <TouchControlBar visible zoomScale={1} sendCtrl={sendCtrl} onPasteText={paste.pasteText} />
        <button onClick={() => openToolWindow("web", {id:"pc/1",name:"Demo"}, "files")}>Files</button>
      </div>;
    }
    const root = createRoot(document.querySelector("#root"));
    root.render(<Fixture />);
    window.showShortcutLabels = () => root.render(<>
      <StreamInputPage mode="desktop" prefs={DEFAULT_PREFS} />
      <CommandPalette open devices={[{ id: "pc", name: "Demo", os: "windows", online: true, privacy_active: false, allow_remote_control: true }]} mode="desktop" />
    </>);
    window.showDisplays = (active = 1, count = 5, os = "", hidden = [], busy = "", virtualOnly = false) => root.render(<StreamHudBar
      session={{
        deviceOs: os,
        connState: "connected",
      }}
      display={{
        displayBusy: busy,
        onExtendDisplay: mode => sent.push(["extend", mode ?? null]),
        onDisplayMode: (...mode) => sent.push(mode),
        onRemoveDisplay: id => sent.push(["remove", id]),
        onOpenDisplayWindow: id => sent.push(["detach", id]),
        hiddenDisplayIds: new Set(hidden),
        onStopViewing: id => sent.push(["stop", id]),
        onResumeViewing: id => sent.push(["resume", id]),
        displays: Array.from({ length: count }, (_, i) => ({
        id: i + 1, name: "Display " + (i + 1), is_main: i === 0, is_virtual: os === "windows" ? virtualOnly || i > 0 : i === 1,
        managed: os === "windows" && (virtualOnly || i > 0), removable: os === "windows" && (virtualOnly || i > 0),
        width: 2560, height: 1440, refresh_rate: 60, modes: i>0 ? [{width:1920,height:1080,refresh_rate:144},{width:2560,height:1440,refresh_rate:60}] : undefined,
      })),
        activeDisplayId: active,
        onSelectDisplay: id => sent.push(id),
      }}
      audio={{}}
      clipboard={{}}
      input={{}}
      quality={{}}
      privacy={{}}
    />);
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
    window.showTools = ({ lang = "en-US", viewOnly = false, fixed = false, touch = false, policy = {} } = {}) => {
      setLanguage(lang);
      root.render(<StreamHudBar
        key={lang + viewOnly + fixed + touch}
        session={{
          viewOnly,
          tools: remoteTools({ os: "windows", ...policy }, viewOnly),
          fixedViewOnly: fixed,
          connState: "connected",
          onOpenTool: tool => openToolWindow("web", {id:"pc/1",name:"Demo"}, tool),
        }}
        display={{
          displays: [{id:1,name:"Display 1"},{id:2,name:"Display 2"}],
          activeDisplayId: 1,
        }}
        audio={{}}
        clipboard={{}}
        input={{
          touchBarOpen: touch,
        }}
        quality={{}}
        privacy={{}}
      />);
      return tr(viewOnly ? "expandWatchSettings" : "expandToolsAndQualitySettings");
    };
    function Panels() {
      const [anchor, setAnchor] = useState(null);
      return <div className="flex h-dvh flex-col">
      <button ref={setAnchor} type="button" aria-label="Display menu" />
      <DisplaysMenu anchor={{current: anchor}} onClose={() => {}} displays={[{id:1, name:"Display".repeat(60), is_main:true, is_virtual:true,
        width:3840, height:2160, refresh_rate:120}]} />
      <div className="stream-widgets pointer-events-none">
        <StreamMetricsOverlay rates={{}} stats={{fps:120, rttMs:1234, videoKbps:65000}}
          fpsCap={120} fpsHistory={[]} expanded={false} />
      </div>
      </div>;
    }
    window.showPanels = () => root.render(<Panels />);
    window.showHost = () => root.render(<LocalHostPage winSvc={window.hostService} onChange={next => window.savedHost = next} config={{...DEFAULT_HOST_CONFIG, allow_remote_control: true}} draft={{}} setDraft={() => {}} svcBusy={false} setSvcBusy={() => {}} />);
    window.showError = () => root.render(<StreamStageOverlay onRetry={() => {}} connState="error" connError={"x".repeat(500)} recoveryHint="Check the host’s screen recording permission." />);
    window.showConnecting = () => root.render(<StreamStageOverlay connState="connecting" connStage="Connecting fixture" deviceName="Demo" recoveryHint="Check the host’s screen recording permission." />);
    function OverlayFixture() {
      const [open, setOpen] = useState(false);
      const [value, setValue] = useState("1");
      return <StreamOverlayContext.Provider value>
        <section id="fullscreen-stage">
          <button onClick={() => document.querySelector("#fullscreen-stage").requestFullscreen()}>Full screen</button>
          <button onClick={() => setOpen(true)}>Show confirmation</button>
          <DropdownMenu>
            <DropdownMenuTrigger>Stream actions</DropdownMenuTrigger>
            <DropdownMenuContent><DropdownMenuItem onClick={() => sent.push("menu selected")}>Stream fixture action</DropdownMenuItem></DropdownMenuContent>
          </DropdownMenu>
          <Select aria-label="Transfer limit" value={value} onValueChange={setValue}
            options={[{value:"1", label:"1 MB/s"}, {value:"2", label:"2 MB/s"}]} />
          <ConfirmDialog open={open} title="Confirm display removal" danger confirmOnEnter
            onCancel={() => setOpen(false)} onConfirm={() => { sent.push("confirmed"); setOpen(false); }} />
        </section>
      </StreamOverlayContext.Provider>;
    }
    window.showOverlayFixture = () => root.render(<OverlayFixture />);
    function PrivacyFixture() {
      const privacy = usePrivacyBlackout({
        sendCtrl: raw => (window.privacyRequest = JSON.parse(raw), true),
        showToast: message => window.privacyToast = message,
      });
      window.privacyReply = (enabled, complete, id) => dispatchControlMessage(
        JSON.stringify({type:"privacy.state",enabled,complete,id}),
        {viewOnlyRef:{current:false},onPrivacyState:privacy.onState},
      );
      return <button onClick={privacy.toggle} disabled={privacy.pending} aria-pressed={privacy.enabled}
        data-complete={privacy.complete}>Switch privacy</button>;
    }
    window.clipboardRoundTrip = async () => {
      const source = new Uint8Array(197654);
      for (let i=0; i<source.length; i++) source[i] = i % 251;
      const packets = [];
      const notices = [];
      await sendClipboardImagePayload(new Blob([source], {type:"image/png"}), raw => (packets.push(raw), true), m=>notices.push(m));
      const writes = [];
      const previous = Object.getOwnPropertyDescriptor(navigator, "clipboard");
      Object.defineProperty(navigator, "clipboard", {configurable:true, value:{
        write: async items => {
          const data = new Uint8Array(await (await items[0].getType("image/png")).arrayBuffer());
          writes.push(data.length === source.length && data.every((value,i)=>value===source[i]));
        },
      }});
      try {
        const ctx = {viewOnlyRef:{current:false},clipMode:"text_image",clipImgAsmRef:{current:null},showToast:m=>notices.push(m)};
        for (const raw of packets) await dispatchControlMessage(raw,ctx);
        const corrupt = {...JSON.parse(packets[0]),hash:"0".repeat(64)};
        for (const raw of [JSON.stringify(corrupt),...packets.slice(1)]) await dispatchControlMessage(raw,ctx);
        return {writes, chunked:packets.length>2 && packets.every(raw=>raw.length<65536), detected:notices.at(-1)?.includes("verification")};
      } finally {
        if (previous) Object.defineProperty(navigator,"clipboard",previous);
        else delete navigator.clipboard;
      }
    };
    window.takeScreenshot = async () => {
      const src=document.createElement("canvas");
      src.width=24; src.height=12;
      return captureStageScreenshot(src,24,12,90,"test screen",()=>{});
    };
    window.showPrivacy = () => root.render(<PrivacyFixture />);
    function MicrophoneFixture() {
      const mic = useMicPassthrough({
        connState:"connected",
        sendCtrl: packet => {
          if (typeof packet === "string") {
            const msg = JSON.parse(packet);
            if (msg.type === "mic.start") window.micID = msg.mic;
            if (msg.type === "mic.stop") window.micStop = msg.mic;
          } else {
            const frame = new DataView(packet.buffer,packet.byteOffset,packet.byteLength);
            window.micFrames.push([packet.length, packet[0], frame.getUint32(1)]);
            if (window.failMic) return false;
          }
          return true;
        },
        showToast: msg => window.micToast = msg,
      });
      window.micOn = mic.micOn;
      window.micAck = (micID, ok) => dispatchControlMessage(
        JSON.stringify({type:"mic.ack",mic:micID,ok,error:ok ? "" : "unavailable"}),
        { viewOnlyRef: {current:false}, onMicAck:mic.onMicAck }
      );
      return <button onClick={mic.toggleMic}>Request microphone</button>;
    }
    window.showMicrophoneFixture = () => {
      Object.defineProperty(navigator.mediaDevices, "getUserMedia", {
        configurable: true, value: () => new Promise(resolve => { window.allowMicrophone = resolve; }),
      });
      root.render(<MicrophoneFixture />);
    };
    window.hideFixture = () => root.render(null);
    window.showTransferAndConnectControls = (failed = false, transferring = false) => {
      const queue = {
        tasks: [{ id: "sample", name: "sample.txt", state: failed ? "failed" : transferring ? "transferring" : "completed",
          error: failed ? "File failed " + "x".repeat(300) : "", bytes: 1, total: transferring ? 4 : 1, source: { file: {} } }],
        limit: 1, finished: () => !transferring, setRate: () => {},
      };
      root.render(<>
        <DeviceCard device={{ id: "pc", name: "Sample PC", os: "windows", codecs: "H264", online: true, privacy_active: false, allow_remote_control: true }}
          index={0} mode="web" localDeviceId="" onlineCount={1} onRegisterEl={() => {}} />
        <div id="floating-tray"><StreamOverlayContext.Provider value><TransferTray queue={queue} /></StreamOverlayContext.Provider></div>
        <div id="docked-tray"><TransferTray queue={queue} docked /></div>
      </>);
    };

  `);
// Chromium can fetch worklet modules outside Playwright route interception.
const micModule = readFileSync("../server/internal/webui/dist/mic-capture.js");
const server = createServer((req, res) => {
  if (req.url === "/mic-capture.js") {
    res.writeHead(200, { "Content-Type": "text/javascript" });
    return res.end(micModule);
  }
  res.writeHead(200, { "Content-Type": "text/html" });
  res.end(`<!doctype html><html lang="en"><style>${css}</style><body><div id="root"></div></body></html>`);
});
const browser = await launchBrowser();
try {
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const fixtureOrigin = `http://127.0.0.1:${server.address().port}`;
  const page = await browser.newPage({ viewport: { width: 800, height: 600 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(7000);
  await page.addInitScript(() => {
    window.blockStreamStorage = true;
    window.blockedStreamWrites = [];
    for (const method of ["getItem", "setItem"]) {
      const original = Storage.prototype[method];
      Storage.prototype[method] = function (key, ...args) {
        if (window.blockStreamStorage && /^xdesk\.(hud|metrics)\./.test(key)) {
          if (method === "setItem") window.blockedStreamWrites.push(key);
          throw new DOMException("Storage unavailable", "SecurityError");
        }
        return original.call(this, key, ...args);
      };
    }
  });
  const storageErrors = [];
  page.on("pageerror", error => {
    if (error.message.includes("Storage unavailable")) storageErrors.push(error.message);
  });
  await page.goto(fixtureOrigin);
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  assert.deepEqual(await page.evaluate(() => [
    '{"type":"audio.prefs"}', '{"type":"system.power"}', "null", "{!", new Uint8Array([1]),
  ].map(window.isViewOnlyControlMessage)), [true, false, false, false, false]);
  const dockHandle = await page.locator(".hud-handle").boundingBox();
  const dockCenter = dockHandle.x + dockHandle.width / 2;
  await page.mouse.move(dockCenter, dockHandle.y + dockHandle.height / 2);
  await page.mouse.down();
  await page.mouse.move(dockCenter + 90, dockHandle.y + dockHandle.height / 2, { steps: 4 });
  await page.mouse.up();
  assert.ok((await page.locator(".hud-handle").boundingBox()).x > dockHandle.x + 60);
  assert.deepEqual(await page.evaluate(() => window.blockedStreamWrites), ["xdesk.hud.x"]);
  await page.reload();
  await page.evaluate(() => { window.blockStreamStorage = false; });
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
  await page.waitForTimeout(100);
  assert.equal(await page.evaluate(() => sent.length), 1, "Typing must not race the host clipboard write");
  assert.equal(await input.inputValue(), "拼音");
  await page.evaluate(() => pasteAck(sent[0].paste_id, false));
  await button("Send").waitFor();
  await button("Send").click();
  const retry = await page.evaluate(() => sent[1].paste_id);
  assert.ok(retry);
  await page.evaluate(() => pasteAck(sent[0].paste_id, true));
  assert.equal(await page.evaluate(() => sent.length), 2, "Late replies cannot accept a retry");
  await page.evaluate(id => pasteAck(id, true), retry);
  await page.waitForFunction(() => document.querySelector("input").value === "");
  assert.deepEqual(await page.evaluate(() => sent.slice(2).map(p => [p.vk, p.down])),
    [[17, true], [86, true], [86, false], [17, false]]);
  console.log("Touch paste waits for a matching host write and keeps the draft on rejection.");

  const popup = page.waitForEvent("popup");
  await button("Files").click();
  const files = await popup;
  await files.waitForURL(fixtureOrigin + "/?files=pc%2F1");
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
  const handle = page.locator("header button");
  const rect = await handle.boundingBox();
  assert.equal(await handle.evaluate(el => el.getAnimations().length), 0);
  await page.mouse.move(rect.x + rect.width / 2, 2);
  await page.waitForFunction(() => document.querySelector("header button").getBoundingClientRect().top === 0);
  const center = rect.x + rect.width / 2;
  await page.mouse.move(center + 15, 10);
  await page.mouse.down();
  await page.mouse.move(center + 115, 10, { steps: 10 });
  const moved = await handle.boundingBox();
  assert.ok(Math.abs(moved.x - rect.x - 100) < 1);
  assert.equal(moved.width, rect.width);
  assert.equal(await page.evaluate(() => localStorage.getItem("xdesk.hud.x")), null);
  await page.mouse.up();
  assert.ok(Math.abs(await page.evaluate(() => Number(localStorage.getItem("xdesk.hud.x"))) - 62.5) < 0.1);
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
  await terminal.waitForURL(fixtureOrigin + "/?terminal=pc%2F1");
  await terminal.close();
  // Restrict only the advertised tools. An unavailable microphone or embedding
  // policy must not leave a dead action in the toolbar.
  await button("Microphone").waitFor();
  await button("Full screen").waitFor();
  await page.evaluate(() => {
    window.originalWorklet = Object.getOwnPropertyDescriptor(window, "AudioWorkletNode");
    Object.defineProperty(window, "AudioWorkletNode", { configurable: true, value: undefined });
    Object.defineProperty(document, "fullscreenEnabled", { configurable: true, value: false });
    window.showTools({ policy: { files_available: false, terminal_available: true } });
  });
  await button("Microphone").waitFor({ state: "detached" });
  assert.equal(await button("Full screen").count(), 0);
  await button("Expand tools and quality settings").click();
  await button("Remote terminal").waitFor();
  for (const name of ["File manager", "Send files"]) assert.equal(await button(name).count(), 0);
  assert.equal(await page.locator('.hud-tools input[type="file"]').count(), 0);
  await page.evaluate(() => window.showTools({ policy: { files_available: true, terminal_available: false } }));
  await button("Send files").waitFor();
  await button("File manager").waitFor();
  assert.equal(await button("Remote terminal").count(), 0);
  await button("Collapse tools and quality settings").click();
  await page.evaluate(() => {
    Object.defineProperty(window, "AudioWorkletNode", window.originalWorklet);
    delete window.originalWorklet;
    delete document.fullscreenEnabled;
  });
  console.log("Stream tools follow host policy, media support and fullscreen availability.");
  await page.setViewportSize({ width: 1090, height: 720 });
  for (const lang of ["zh-CN", "en-US"]) {
    for (const mode of [{}, { touch: true }, { viewOnly: true }, { viewOnly: true, fixed: true }]) {
      const label = await page.evaluate(options => window.showTools(options), { lang, ...mode });
      await button(label).click();
      const tools = page.locator(".hud-tools");
      await tools.waitFor();
      const groups = await tools.evaluate(panel => [...panel.children].map(group => {
        const keys = [...group.querySelectorAll("button")];
        return {
          count: keys.length,
          width: group.clientWidth,
          panelWidth: panel.clientWidth,
          gap: group.getBoundingClientRect().right - keys.at(-1).getBoundingClientRect().right,
          inline: group.querySelector("small").getBoundingClientRect().bottom > keys[0].getBoundingClientRect().top,
          overflow: keys.some(key => key.scrollWidth > key.clientWidth + 1),
        };
      }));
      assert.ok(groups[0].panelWidth >= 1020 && groups.every(group => !group.overflow), JSON.stringify(groups));
      if (mode.viewOnly) {
        assert.deepEqual(groups.map(group => group.count), [mode.fixed ? 3 : 4]);
        assert.ok(groups[0].inline && groups[0].width === groups[0].panelWidth, JSON.stringify(groups));
      } else {
        assert.deepEqual(groups.map(group => group.count), [5, mode.touch ? 5 : 4, 2]);
        assert.ok(groups.slice(0, 2).every(group => Math.abs(group.gap) < 1), JSON.stringify(groups));
      }
    }
  }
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
  assert.equal(await button("Send key combos").count(), 0);
  await page.evaluate(() => window.showDisplays(1, 1, "Unknown amd64"));
  await button("Send key combos").waitFor({state:"hidden"});
  await page.evaluate(() => window.showDisplays(1, 1, "darwin arm64"));
  await button("Send key combos").click();
  await page.getByRole("menuitem", { name: /Spotlight/ }).waitFor();
  assert.equal(await page.getByRole("menuitem", { name: /Win|Ctrl\+Alt\+Del/ }).count(), 0);
  await page.keyboard.press("Escape");
  await button("Wireless display").click();
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), ["extend", null]);
  assert.equal(await page.getByRole("menu").count(), 0);
  await page.evaluate(() => window.showDisplays(1, 1, "linux"));
  await button("Wireless display").waitFor({ state: "hidden" });
  assert.equal(await button("Add wireless display").count(), 0);
  await button("Send key combos").click();
  await page.getByRole("menuitem", { name: /Super\+D/ }).waitFor();
  assert.equal(await page.getByRole("menuitem", { name: /Ctrl\+Alt\+Del/ }).count(), 0);
  await page.keyboard.press("Escape");
  await page.evaluate(() => window.showDisplays(1, 1, "windows"));
  await tab(0).waitFor();
  await button("Add wireless display").click();
  const createMenu = page.getByRole("menu");
  await createMenu.waitFor();
  assert.ok(await createMenu.evaluate(el => el.closest(".dark") && getComputedStyle(el).backdropFilter.includes("blur")));
  await createMenu.getByRole("menuitem", {name:"Use host defaults", exact:true}).click();
  assert.deepEqual(await page.evaluate(() => sent.at(-1)), ["extend", null]);
  await page.setViewportSize({width: 1000,height: 650});
  await page.evaluate(() => window.showDisplays(2, 2, "windows"));
  await button("Add wireless display").click();
  await createMenu.getByRole("menuitem", {name:"2560×1440 @ 60 Hz"}).waitFor();
  assert.equal(await createMenu.getByRole("menuitem", {name:"1920×1080 @ 144 Hz"}).count(), 0);
  await page.keyboard.press("End");
  const highlighted = page.locator("[data-highlighted]:focus");
  const moreResolutions = createMenu.getByRole("menuitem", {name:"More resolutions"}).and(highlighted);
  await moreResolutions.waitFor();
  assert.notEqual(await moreResolutions.evaluate(el => getComputedStyle(el).backgroundColor), "rgba(0, 0, 0, 0)");
  await page.keyboard.press("Enter");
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
  const resumeDisplay = page.getByRole("menuitem", {name:/Resume viewing.*Display 2/});
  await resumeDisplay.focus();
  await resumeDisplay.and(highlighted).waitFor();
  assert.notEqual(await resumeDisplay.evaluate(el => getComputedStyle(el).backgroundColor), "rgba(0, 0, 0, 0)");
  await page.keyboard.press("ArrowDown");
  const openDisplay = page.getByRole("menuitem", {name:/Open this display in a new window/}).and(highlighted);
  await openDisplay.waitFor();
  assert.notEqual(await openDisplay.evaluate(el => getComputedStyle(el).backgroundColor), "rgba(0, 0, 0, 0)");
  await page.keyboard.press("ArrowUp");
  await resumeDisplay.and(highlighted).waitFor();
  await page.keyboard.press("Enter");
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
  await page.evaluate(() => {
    window.blockStreamStorage = true;
    window.showPanels();
  });
  const display = page.getByRole("menuitem");
  await display.waitFor();
  assert.ok(await display.evaluate(el => el.scrollWidth <= el.clientWidth && el.getBoundingClientRect().right <= innerWidth));
  const metrics = page.locator("footer button").first();
  assert.equal(await metrics.getAttribute("aria-expanded"), "false");
  await metrics.click();
  await page.locator('footer button[aria-expanded="true"]').waitFor();
  const transportBadge = page.locator("footer .bg-emerald-surface").first();
  assert.ok(await transportBadge.evaluate(el => {
    const color = getComputedStyle(el);
    const channels = value => value.match(/[\d.]+/g).slice(0, 3).map(Number);
    return Math.max(...channels(color.backgroundColor)) < 80 && channels(color.color)[1] > 160;
  }));
  await page.setViewportSize({ width: 800, height: 600 });
  const metricsHeader = await metrics.boundingBox();
  await page.mouse.move(metricsHeader.x + metricsHeader.width / 2, metricsHeader.y + metricsHeader.height / 2);
  await page.mouse.down();
  await page.mouse.move(740, 80, { steps: 4 });
  await page.mouse.up();
  await page.locator('footer[data-corner="top-right"]').waitFor();
  assert.deepEqual(await page.evaluate(() => window.blockedStreamWrites), ["xdesk.metrics.mode", "xdesk.metrics.corner"]);
  assert.deepEqual(storageErrors, []);
  await page.evaluate(() => { window.blockStreamStorage = false; });
  await page.setViewportSize({ width: 320, height: 260 });
  await page.evaluate(() => window.showConnecting());
  assert.equal(await page.getByText("Check the host’s screen recording permission.").count(), 0);
  const connecting = page.getByRole("status").filter({ hasText: "Connecting fixture" });
  const progressColor = await connecting.evaluate(el => getComputedStyle(el).color);
  await page.evaluate(() => window.showError());
  await page.getByText("Check the host’s screen recording permission.").waitFor();
  await page.locator("footer").waitFor({ state: "hidden" });
  const connectionError = page.getByRole("alert").filter({ hasText: "x".repeat(500) });
  assert.ok(await connectionError.evaluate(el => el.scrollWidth <= el.clientWidth));
  assert.notEqual(await connectionError.evaluate(el => getComputedStyle(el).color), progressColor);
  assert.ok(await page.locator("button").evaluateAll(nodes => nodes.length === 2 &&
    nodes.every(el => el.getBoundingClientRect().left >= 0 && el.getBoundingClientRect().right <= innerWidth)));
  await page.evaluate(() => {
    window.restartCalls = 0;
    window.__TAURI_INTERNALS__ = {invoke: async cmd => {
      if (cmd === "get_macos_permissions") return { supported:true, screen_recording:true, accessibility:true };
      if (cmd === "get_macos_virtual_gamepad") return false;
      if (cmd === "restart_app") window.restartCalls++;
      return null;
    }};
    window.showHost();
  });
  const gamepadMapping = page.getByRole("switch", {name:"Map gamepad to keyboard and mouse"});
  await gamepadMapping.waitFor();
  await page.getByText(/This host lacks the virtual gamepad entitlement/).waitFor();
  assert.equal(await gamepadMapping.getAttribute("aria-checked"), "false");
  await gamepadMapping.click();
  await page.waitForFunction(() => window.savedHost?.mac_gamepad_mapping === true);
  assert.equal(await button("Set up signing").count(), 0);
  const restart = button("Restart XDesk now");
  await restart.click();
  const restartDialog = page.getByRole("dialog", { name: "Restart XDesk now" });
  await restartDialog.getByText(/interrupt active remote control sessions/).waitFor();
  assert.equal(await page.evaluate(() => window.restartCalls), 0);
  await restartDialog.getByRole("button", { name: "Cancel" }).click();
  await restartDialog.waitFor({ state: "hidden" });
  await restart.click();
  await restartDialog.getByRole("button", { name: "Restart XDesk now" }).click();
  assert.equal(await page.evaluate(() => window.restartCalls), 1);
  await page.evaluate(() => window.showError());
  await gamepadMapping.waitFor({state:"detached"});
  console.log("Mac gamepad mapping requires explicit opt-in");
  await page.evaluate(() => {
    Object.defineProperty(navigator, "platform", {value: "Win32"});
    window.hostService = {installed:true, running:true, supported:true};
    window.driver = "missing";
    window.installs = 0;
    window.__TAURI_INTERNALS__ = {invoke: async cmd => {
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
  assert.equal(await gamepadMapping.count(), 0);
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
  await page.getByRole("alert").filter({ hasText: /Could not read the Windows driver store/ }).waitFor();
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
  console.log("Display session restores its confirmed screen and clears an empty display snapshot");
  console.log("Windows driver status across navigation and retry passed");
  console.log("Stream HUD, IME, file window reuse and narrow error layout passed");
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.evaluate(() => window.showOverlayFixture());
  await button("Full screen").click();
  await page.waitForFunction(() => document.fullscreenElement?.id === "fullscreen-stage");
  await page.evaluate(() => {
    window.modalMotion = [];
    document.addEventListener("animationstart", e => {
      if (e.animationName.startsWith("xdesk-modal")) modalMotion.push(e.animationName);
    });
  });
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
  assert.deepEqual(await page.evaluate(() => modalMotion), ["xdesk-modal-enter", "xdesk-modal-exit"]);
  await page.getByRole("combobox", {name:"Transfer limit"}).click();
  await page.locator("#fullscreen-stage").getByRole("option", {name:"2 MB/s"}).click();
  await button("Stream actions").click();
  await page.locator("#fullscreen-stage").getByRole("menuitem", {name:"Stream fixture action"}).click();
  assert.equal(await page.evaluate(() => sent.at(-1)), "menu selected");
  await page.evaluate(() => document.exitFullscreen());
  await page.waitForFunction(() => !document.fullscreenElement);
  await button("Stream actions").click();
  const restoredAction = page.getByRole("menuitem", {name:"Stream fixture action"});
  await restoredAction.waitFor();
  assert.equal(await page.locator("#fullscreen-stage").getByRole("menuitem").count(), 0);
  await restoredAction.click();

  await page.bringToFront();
  assert.deepEqual(await page.evaluate(() => window.clipboardRoundTrip()), {writes:[true], chunked:true, detected:true});
  const [capture] = await Promise.all([page.waitForEvent("download"),page.evaluate(() => window.takeScreenshot())]);
  assert.match(capture.suggestedFilename(), /^xdesk-test_screen-.*\.png$/);
  const png = readFileSync(await capture.path());
  assert.deepEqual([png.readUInt32BE(16),png.readUInt32BE(20)],[12,24]);
  await capture.delete();
  console.log("Clipboard image framing, corruption rejection and rotated screenshot download passed");
  await page.evaluate(() => window.showPrivacy());
  const privacyButton = button("Switch privacy");
  await privacyButton.click();
  assert.equal(await privacyButton.isDisabled(), true);
  assert.equal(await privacyButton.getAttribute("aria-pressed"), "false");
  await page.evaluate(async () => {
    await window.privacyReply(false, true);
    await window.privacyReply(true, true, "stale");
  });
  assert.equal(await privacyButton.isDisabled(), true);
  assert.equal(await page.evaluate(() => window.privacyToast), undefined);
  await page.evaluate(() => window.privacyReply(true, false, window.privacyRequest.id));
  await page.waitForFunction(() => window.privacyToast?.includes("incomplete") && document.querySelector('[data-complete="false"][aria-pressed="true"]'));
  assert.equal(await privacyButton.getAttribute("aria-pressed"), "true");
  assert.equal(await privacyButton.getAttribute("data-complete"), "false");
  await privacyButton.click();
  assert.equal(await page.evaluate(() => window.privacyRequest.enabled), false);
  await page.evaluate(() => window.privacyReply(false, true, window.privacyRequest.id));
  await page.waitForFunction(() => window.privacyToast?.includes("restored") && document.querySelector('[data-complete="true"][aria-pressed="false"]'));
  assert.equal(await privacyButton.getAttribute("aria-pressed"), "false");
  console.log("Privacy waits for a matching reply, reflects partial changes and confirms restore");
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

  // Real AudioWorklet with a silent media stream. No access to the local microphone.
  await page.evaluate(() => {
    window.micFrames = [];
    window.showMicrophoneFixture();
    const ctx = window.syntheticAudio = new AudioContext();
    const source = ctx.createConstantSource();
    source.offset.value = 0;
    source.start();
    Object.defineProperty(navigator.mediaDevices, "getUserMedia", {
      configurable: true, value: async () => {
        const dest = ctx.createMediaStreamDestination();
        source.connect(dest);
        window.micTrack = dest.stream.getAudioTracks()[0];
        return dest.stream;
      },
    });
  });
  await button("Request microphone").click();
  await page.waitForFunction(() => window.micID);
  await page.evaluate(() => micAck(micID + 1, true));
  await page.waitForTimeout(150);
  assert.deepEqual(await page.evaluate(() => [micOn, micFrames.length]), [false, 0]);
  await page.evaluate(() => micAck(micID, false));
  await page.waitForFunction(() => micTrack.readyState === "ended" && !micOn);
  const firstID = await page.evaluate(() => micID);
  await button("Request microphone").click();
  await page.waitForFunction(first => micID !== first, firstID);
  await page.evaluate(() => micAck(micID, true));
  await page.waitForFunction(() => micOn && micFrames.length > 1);
  const nextID = await page.evaluate(() => micID);
  assert.deepEqual(await page.evaluate(() => micFrames[0]), [645, 5, nextID]);
  await page.evaluate(() => { window.failMic = true; });
  await page.waitForFunction(() => !micOn && micStop === micID && micTrack.readyState === "ended");
  await page.evaluate(() => { window.failMic = false; });
  await button("Request microphone").click();
  await page.waitForFunction(last => micID !== last, nextID);
  await page.evaluate(() => micAck(micID, true));
  await page.waitForFunction(() => micOn);
  await page.evaluate(() => window.dispatchEvent(new Event("pagehide")));
  await page.waitForFunction(() => !micOn && micStop === micID && micTrack.readyState === "ended");
  const thirdID = await page.evaluate(() => micID);
  await button("Request microphone").click();
  await page.waitForFunction(last => micID !== last, thirdID);
  await page.evaluate(() => {
    const real = window.setTimeout;
    window.setTimeout = (fn, ms, ...args) => real(fn, ms === 6000 ? 180 : ms, ...args);
    micAck(micID, true);
    micAck(micID, true);
    window.setTimeout = real;
  });
  await page.waitForFunction(() => micOn);
  await page.waitForFunction(() => !micOn && micStop === micID && micTrack.readyState === "ended");
  await page.evaluate(() => syntheticAudio.close());
  console.log("Microphone frames wait for the correct host acknowledgement and stop on write failure.");

  await page.evaluate(() => window.showTransferAndConnectControls(true));
  for (const tray of ["#floating-tray", "#docked-tray"]) {
    const failure = page.locator(tray).getByRole("alert").filter({ hasText: "File failed" });
    assert.ok(await failure.evaluate(el => el.scrollWidth <= el.clientWidth));
  }
  await page.evaluate(() => window.showTransferAndConnectControls(false, true));
  const progress = page.locator("#docked-tray").getByRole("progressbar", { name: "sample.txt" });
  await progress.waitFor();
  assert.equal(await progress.getAttribute("aria-valuenow"), "25");
  assert.equal(await progress.evaluate(el => el.firstElementChild.style.transform), "scaleX(0.25)");

  await page.evaluate(() => window.showTransferAndConnectControls());
  await page.locator("[data-transfer-tray] [role=alert]").first().waitFor({ state: "hidden" });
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
  server.close();
  await browser.close();
}
