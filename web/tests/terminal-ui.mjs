// Run after npm run build using the same Playwright setup as stream-ui.mjs.
import assert from "node:assert/strict";
import { buildFixture, launchBrowser, productionCSS } from "./ui-fixture.mjs";

const css = productionCSS();
const fixture = await buildFixture(`
    import {createRoot} from "react-dom/client";
    import {HeadlessPage} from "./src/pages/HeadlessPage";
    import {setStoredToken} from "./src/lib/api";
    import {setLanguage} from "./src/i18n";
    setStoredToken("fixture");
    setLanguage("en-US");
    const tool = location.search.slice(1).split("=")[0];
    window.relays = [];
    window.messages = [];
    let signalSocket;
    window.WebSocket = class {
      static OPEN = 1;
      readyState = 1;
      bufferedAmount = 0;
      constructor(url) {
        const relay = url.includes("/ws/relay");
        if (relay) {
          relays.push(this);
          if (window.dropNextSignal) {
            window.dropNextSignal = false;
            signalSocket.close();
          }
        } else signalSocket = this;
        queueMicrotask(() => {
          this.onopen?.();
          if (!relay) {
            this.onmessage({data: JSON.stringify({type:"ws.ready", to: "peer"})});
          }
          else this.receive({type:"session.ready", mode:tool, os:"darwin"});
        });
      }
      receive(pkt) {
        this.onmessage?.({data: new Uint8Array([3,...new TextEncoder().encode(JSON.stringify(pkt))]).buffer});
      }
      send(raw) {
        const pkt = JSON.parse(typeof raw==="string" ? raw : new TextDecoder().decode(raw.slice(1)));
        messages.push({...pkt,relay:relays.indexOf(this)});
        if (pkt.type==="pty.open") this.receive({type:"pty.opened", id:pkt.id,shell:"/bin/zsh"});
        if (pkt.type==="fs.list") this.receive({
          type:"fs.list.res", path:"/remote", entries:[{name:"large.bin",path:"/remote/large.bin",size:10485760,is_dir:false}]
        });
        if (pkt.type==="workspace.list") this.receive({
          type:"workspace.list", extend:true, apps:[{id:"notes",name:"Notes",kind:"app"}],
          displays:[
            {id:1,name:"Main monitor " + "A".repeat(128),width:2560,height:1600,is_main:true},
            {id:2,name:"Second monitor " + "B".repeat(128),width:1920,height:1080,is_virtual:true}
          ]
        });
      }
      close(){this.readyState=3;this.onclose?.();}
    };
    const fromStream = window.desktop && tool === "workspace" && !window.workspaceFromDevices;
    createRoot(document.getElementById("root")).render(<HeadlessPage mode={window.desktop ? "desktop" : "web"} initialTool={tool}
      inline={fromStream} returnToStream={fromStream}
      openDesktop={window.desktop && tool === "workspace" ? () => window.desktopOpens = (window.desktopOpens ?? 0) + 1 : undefined}
      device={{id:"demo",name:"Demo",os:"darwin"}} onClose={()=>window.didClose=true}/>);
  `, { outdir: "out", plugins: [{
    name: "terminal-transport-fixture",
    setup(build) {
      build.onLoad({filter: /pairing\.ts$/}, () => ({ contents: "export const controllerKey = async () => ({})" }));
      build.onLoad({filter: /secureRelay\.ts$/}, () => ({
        contents: "export class SecureRelay { constructor(url) { return new WebSocket(url); } }",
      }));
    },
  }] });
const browser = await launchBrowser();
async function openTool(platform, tool = "terminal", desktop = false, { workspaceFromDevices, hasTouch = false, dropNextSignal, mockClock } = {}) {
  const page = await browser.newPage({ viewport: { width: 800, height: 480 }, hasTouch });
  if (mockClock) await page.clock.install();
  await page.addInitScript((value) => Object.defineProperty(navigator, "platform", { value }), platform);
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.context().route("**/*", (route) =>
    route.request().url().includes("ws-ticket")
      ? route.fulfill({ json: { ticket: "ticket" } })
      : route.fulfill({
          contentType: "text/html",
          body: "<!doctype html><style>" + css + '</style><div id="root"></div>',
        }),
  );
  await page.goto("http://localhost/?" + tool + "=demo");
  if (dropNextSignal) await page.evaluate(() => { window.dropNextSignal = true; });
  if (desktop)
    await page.evaluate(({ platform, tool, workspaceFromDevices }) => {
      window.desktop = true;
      window.workspaceFromDevices = workspaceFromDevices;
      window.calls = [];
      window.callArgs = [];
      window.__TAURI_INTERNALS__ = {
        metadata: { currentWindow: { label: "tool-" + tool + "-demo" } },
        transformCallback: (handler) => handler,
        invoke: async (cmd, args) => {
          window.calls.push(cmd);
          window.callArgs.push({ cmd, args });
          if (cmd === "plugin:event|listen") {
            if (args.event === "tauri://close-requested") window.requestNativeClose = () => args.handler({ id: 1, payload: null });
            return 1;
          }
          if (cmd === "local_browse") return { id: 1, path: "/local", parent: "/", entries: [] };
          if (cmd === "local_pin") return 2;
          if (cmd === "open_stream_window") return !window.rejectStreamWindow;
        }
      };
      if (tool === "files") window.__XDESK_TOOL_DEVICE_ID__ = "demo";
      Object.defineProperty(navigator, "userAgent", {
        value: platform === "MacIntel" ? "Macintosh" : platform === "Win32" ? "Windows NT" : "Linux",
      });
      Object.defineProperty(navigator, "maxTouchPoints", { value: platform === "Win32" ? 1 : 0 });
    }, { platform, tool, workspaceFromDevices });
  for (const file of fixture.outputFiles) {
    if (file.path.endsWith(".css")) await page.addStyleTag({ content: file.text });
    else await page.addScriptTag({ content: file.text });
  }
  return { page, errors };
}
async function checkPlatform(platform) {
  const mod = platform === "MacIntel" ? "Meta" : "Control+Shift";
  const { page, errors } = await openTool(platform);
  const tab = (name) => page.getByRole("tab", { name, exact: true });
  const button = (name) => page.getByRole("button", { name, exact: true });
  await tab("zsh 1").waitFor();
  assert.match(await tab("zsh 1").getAttribute("data-tip"), /\/bin\/zsh/);
  assert.equal(await page.getByText("/bin/zsh", { exact: true }).count(), 0);
  assert.equal(await page.getByRole("tablist").locator("span[role=img]").count(), 0);
  for (const dark of [false, true]) {
    await page.evaluate((value) => document.documentElement.classList.toggle("dark", value), dark);
    assert.equal(
      await tab("zsh 1").evaluate((el) => getComputedStyle(el.parentElement).backgroundColor),
      dark ? "rgb(24, 24, 27)" : "rgb(255, 255, 255)",
    );
    const newTab = button("New terminal tab");
    await newTab.hover();
    assert.equal(
      await newTab.evaluate(async el => {
        await new Promise(requestAnimationFrame);
        await Promise.allSettled(el.getAnimations().map(animation => animation.finished));
        return getComputedStyle(el).backgroundColor.replace(/^rgba/, "rgb").replace(/, 1\)$/, ")");
      }),
      dark ? "rgb(39, 39, 42)" : "rgb(244, 244, 245)",
    );
    assert.ok(
      await page
        .locator(".xterm")
        .evaluate((el) => el.getBoundingClientRect().top - el.closest("section").getBoundingClientRect().top >= 10),
    );
  }
  assert.ok(await page.locator(".xterm-rows").first().evaluate(el => {
    const stack = getComputedStyle(el).fontFamily;
    return stack.includes("Cascadia Mono") && stack === getComputedStyle(el.closest(".font-mono")).fontFamily;
  }), "xterm must use the shared monospace stack");
  assert.equal(await page.evaluate(() => messages.filter(p => p.type === "pty.open").length), 1,
    "theme changes must not restart a running shell");
  await tab("zsh 1").press("F2");
  await page.getByRole("textbox", { name: "Rename tab" }).press("Escape");
  await tab("zsh 1").waitFor();
  await button("New terminal tab").click();
  await tab("zsh 2").waitFor();
  assert.equal(await page.evaluate(() => messages.filter((p) => p.type === "relay.request").length), 1);
  assert.equal(await page.evaluate(() => relays.length), 1);
  const ids = await page.evaluate(() => messages.filter((p) => p.type === "pty.open").map((p) => p.id));
  assert.equal(new Set(ids).size, 2);
  await page.keyboard.type("b");
  await page.waitForFunction((id) => messages.some((p) => p.type === "pty.input" && p.relay === 0 &&
    p.id === id && atob(p.data) === "b"), ids[1]);
  await tab("zsh 1").click();
  await page.keyboard.type("a");
  await page.waitForFunction((id) => messages.some((p) => p.type === "pty.input" && p.relay === 0 &&
    p.id === id && atob(p.data) === "a"), ids[0]);
  for (const key of ["w", "n", "t"]) await page.keyboard.press("Control+" + key);
  await page.waitForFunction((id) =>
    messages
      .filter((p) => p.type === "pty.input" && p.relay === 0 && p.id === id)
      .map((p) => atob(p.data))
      .join("")
      .includes("\x17\x0e\x14"), ids[0],
  );
  assert.equal(await page.getByRole("tab").count(), 2);
  assert.equal(page.context().pages().length, 1);
  const openedWindow = page.waitForEvent("popup");
  await page.keyboard.press(mod + "+n");
  const newWindow = await openedWindow;
  await newWindow.waitForURL("http://localhost/?terminal=demo");
  await newWindow.close();
  await tab("zsh 1").dblclick();
  const input = page.getByRole("textbox", { name: "Rename tab" });
  await input.fill("Build");
  await input.press("Enter");
  await tab("Build").dragTo(tab("zsh 2"));
  await page.waitForFunction(() => document.querySelector("[role=tab]").textContent === "zsh 2");
  await page.keyboard.press(mod + "+t");
  await tab("zsh 3").waitFor();
  await page.keyboard.press(mod + "+w");
  await tab("zsh 3").waitFor({ state: "detached" });
  await page.waitForFunction(() => messages.some((p) => p.type === "pty.close"));
  assert.deepEqual(await page.evaluate(() => relays.map((r) => r.readyState)), [1]);
  assert.deepEqual(await page.evaluate(() => messages.filter((p) => p.type === "pty.close").map((p) => p.id)),
    [await page.evaluate(() => messages.filter((p) => p.type === "pty.open").at(-1).id)]);
  await page.evaluate(() => relays[0].receive({ type: "pty.exit", id: "retired-shell", code: 0 }));
  assert.equal(await button("Reopen").count(), 0);
  await page.evaluate(() => relays[0].close());
  await button("Reconnect").click();
  await page.waitForFunction(() => relays.length === 2 && messages.filter((m) => m.type === "pty.open").length === 5);
  assert.equal(await page.evaluate(() => new Set(messages.filter((m) => m.type === "pty.open" && m.relay === 1).map((p) => p.id)).size), 2);
  assert.equal(await page.evaluate(() => relays[1].readyState), 1);
  for (const [action, query] of [
    ["New terminal window", "?terminal=demo"],
    ["File manager", "?files=demo"],
  ]) {
    const opened = page.waitForEvent("popup");
    await button(action).click();
    const popup = await opened;
    await popup.waitForURL("http://localhost/" + query);
    await popup.close();
  }
  await page.setViewportSize({ width: 360, height: 460 });
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  await button("Close window").click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor();
  assert.match(await dialog.textContent(), /2 session/);
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });
  assert.equal(await page.evaluate(() => !!window.didClose), false);
  await button("Close window").click();
  await dialog.getByRole("button", { name: "Close window" }).click();
  await page.waitForFunction(() => window.didClose);
  assert.deepEqual(errors, []);
  console.log(
    "Terminal tab multiplexing, isolated input, rename, reorder, shortcuts, reconnect, independent windows and close guard passed.",
  );
  await page.close();
}
async function checkDesktop(platform, tool) {
  const { page, errors } = await openTool(platform, tool, true);
  await page.setViewportSize({ width: 640, height: 420 });
  const header = page.locator("header");
  await header.getByText("Demo", { exact: true }).waitFor();
  const mac = platform === "MacIntel";
  const windows = platform === "Win32";
  assert.equal(await header.evaluate((el) => el.hasAttribute("data-tauri-drag-region")), mac || windows);
  const close = header.getByRole("button", { name: "Close window" });
  assert.equal(await close.count(), windows ? 1 : 0);
  assert.equal(await header.evaluate((el) => getComputedStyle(el).paddingLeft), mac ? "76px" : "12px");
  assert.equal((await header.boundingBox()).height, 48);
  if (tool === "workspace") {
    await page.getByRole("heading", { name: "Remote displays" }).waitFor();
    await page.getByText(/Multi-view assigns .*\. Wireless display/).waitFor();
    for (const width of [320, 640, 1024]) {
      await page.setViewportSize({ width, height: 580 });
      for (const [monitor, label] of [[/Main monitor/, /Primary$/], [/Second monitor/, /Virtual$/]]) {
        const tile = page.getByRole("button", { name: monitor });
        const badge = tile.getByText(label);
        assert.ok(await badge.evaluate(el => {
          const box = el.getBoundingClientRect();
          const button = el.closest("button");
          const bounds = button.getBoundingClientRect();
          return box.width > 0 && box.right <= bounds.right && box.left >= bounds.left &&
            el.scrollWidth <= el.clientWidth && button.scrollWidth <= button.clientWidth;
        }), "Display badge should fit inside the tile at " + width);
        assert.ok(await tile.locator("[data-tip-truncate]").evaluate(el =>
          el.scrollWidth > el.clientWidth && el.textContent === el.dataset.tip
        ), "Only the display name should truncate");
      }
    }
    await page.setViewportSize({ width: 1280, height: 240 });
    const workspace = page.locator("main .settings-page");
    assert.ok(await workspace.evaluate(content => {
      const pane = content.parentElement;
      return content.clientWidth === 920 && pane.getBoundingClientRect().right === innerWidth &&
        pane.scrollHeight > pane.clientHeight && getComputedStyle(pane).overflowY === "auto" &&
        pane.getBoundingClientRect().bottom === innerHeight;
    }), "The workspace must scroll at the window edge while keeping content centered.");
    await page.getByRole("button", { name: /Notes/ }).scrollIntoViewIfNeeded();
    assert.ok(await workspace.evaluate(content => content.parentElement.scrollTop > 0 && scrollY === 0));
    await page.setViewportSize({ width: 640, height: 420 });
    assert.equal(await page.getByRole("status").count(), 0);
    await page.getByRole("button", { name: "Open desktop" }).click();
    await page.getByRole("button", { name: /Main monitor.*Back to stream/ }).click();
    await page.waitForFunction(() => window.desktopOpens === 2);
    assert.equal(await page.evaluate(() => calls.includes("open_stream_window")), false);
    await page.getByRole("button", { name: /Second monitor.*Open in new window/ }).click();
    await page.getByRole("button", { name: "Wireless display (new window)" }).click();
    await page.waitForFunction(() => calls.filter((cmd) => cmd === "open_stream_window").length === 2);
    const windowRequests = await page.evaluate(() => callArgs.filter(({ cmd }) => cmd === "open_stream_window").map(({ args }) => args));
    assert.equal(windowRequests.length, 2);
    assert.equal(windowRequests[0].displayId, 2);
    assert.equal(windowRequests[0].secondary, true);
    assert.equal(windowRequests[1].extend && windowRequests[1].secondary, true);
    await page.getByRole("button", { name: "Multi-view" }).click();
    await page.waitForFunction(() => window.desktopOpens === 3);
    const multiView = await page.evaluate(() => callArgs.filter(({ cmd }) => cmd === "open_stream_window").slice(2));
    assert.deepEqual(multiView.map(({ args }) => [args.displayId, args.screenIndex, args.secondary]), [[2, 1, true]]);
    await page.evaluate(() => window.rejectStreamWindow = true);
    await page.getByRole("button", { name: /Second monitor.*Open in new window/ }).click();
    await page.getByRole("alert").filter({ hasText: "Could not open the stream window" }).waitFor();
    await page.evaluate(() => window.rejectStreamWindow = false);
    await page.getByRole("button", { name: /Second monitor.*Open in new window/ }).click();
    await page.getByRole("status").waitFor({ state: "hidden" });
    await page.getByRole("button", { name: /Notes/ }).click();
    await page.evaluate(() => relays[0].receive({ type: "app.result", id: "notes", ok: false, message: "App failed " + "A".repeat(256) }));
    const launchError = page.getByRole("alert").filter({ hasText: "App failed" });
    assert.ok(await launchError.evaluate(el => el.scrollWidth <= el.clientWidth && el.getBoundingClientRect().right <= innerWidth));
    assert.equal(await page.evaluate(() => !!window.didClose), false);
    await page.getByRole("button", { name: /Notes/ }).click();
    await page.evaluate(() => relays[0].receive({ type: "app.result", id: "notes", ok: true, message: "App launched" }));
    await page.waitForFunction(() => window.didClose === true);
  } else if (tool === "files") {
    await page.getByRole("region", { name: "Remote" }).waitFor();
    assert.equal(await page.getByText("Demo", { exact: true }).count(), 1);
  } else {
    await page.getByRole("tab", { name: "zsh 1" }).waitFor();
    if (windows) await page.getByRole("button", { name: "Ctrl+C" }).waitFor();
    await page.evaluate(() => relays[0].receive({ type: "pty.exit", id: messages.find((p) => p.type === "pty.open").id, code: 0 }));
    await page.getByRole("button", { name: "Reopen" }).click();
    await page.waitForFunction(() => messages.filter((p) => p.type === "pty.open").length === 2);
  }
  if (windows) {
    await header.getByRole("button", { name: "Minimize" }).click();
    await header.getByRole("button", { name: "Maximize or restore" }).click();
    await page.waitForFunction(() => calls.includes("window_minimize") && calls.includes("window_toggle_maximize"));
    await close.click();
    await page.getByRole("dialog").waitFor();
  }
  assert.deepEqual(errors, []);
  await page.close();
}
try {
  const idle = await openTool("MacIntel", "terminal", true, { mockClock: true });
  await idle.page.getByRole("tab", { name: "zsh 1", exact: true }).waitFor();
  await idle.page.evaluate(() => {
    relays[0].receive({ type: "session.ready", mode: "terminal" });
    messages.length = 0;
  });
  const activity = () => idle.page.evaluate(() => messages
    .filter(p => p.type !== "pty.resize").map(p => [p.type, p.relay]));
  await idle.page.clock.fastForward(20_000);
  await idle.page.evaluate(() => { relays[0].bufferedAmount = 128; });
  await idle.page.clock.fastForward(20_000);
  await idle.page.evaluate(() => { relays[0].bufferedAmount = 0; });
  await idle.page.clock.fastForward(20_000);
  await idle.page.clock.fastForward(6000);
  assert.deepEqual(await activity(), [
    ["ping", -1], ["relay.ping", 0], ["ping", -1], ["ping", -1], ["relay.ping", 0],
  ]);
  await idle.page.evaluate(() => relays[0].onerror());
  await idle.page.getByText("Connection interrupted", { exact: true }).waitFor();
  const stopped = await activity();
  await idle.page.clock.fastForward(70_000);
  assert.deepEqual(await activity(), stopped);
  assert.equal(await idle.page.evaluate(() => relays.length), 1);
  assert.deepEqual(idle.errors, []);
  await idle.page.close();

  const interrupted = await openTool("Linux x86_64", "terminal", false, { dropNextSignal: true });
  await interrupted.page.getByText("Connection interrupted", { exact: true }).waitFor();
  assert.equal(await interrupted.page.evaluate(() => messages.filter(p => p.type === "relay.request").length), 0);
  await interrupted.page.getByRole("button", { name: "Reconnect", exact: true }).click();
  await interrupted.page.getByRole("tab", { name: "zsh 1", exact: true }).waitFor();
  assert.deepEqual(interrupted.errors, []);
  await interrupted.page.close();
  const touchTerminal = await openTool("Linux x86_64", "terminal", false, { hasTouch: true });
  const touchClose = touchTerminal.page.getByRole("tablist").getByRole("button", { name: /close terminal tab/i });
  await touchClose.waitFor();
  assert.ok(await touchClose.evaluate(el => {
    const button = el.getBoundingClientRect();
    const row = el.parentElement.getBoundingClientRect();
    return button.height >= 40 && row.top <= button.top && row.bottom >= button.bottom;
  }), "The touch close button must fit within the tab");
  await touchTerminal.page.close();
  for (const platform of ["MacIntel", "Linux x86_64"]) {
    for (const tool of ["workspace", "files", "terminal"]) await checkDesktop(platform, tool);
  }
  await checkDesktop("Win32", "terminal");
  const fileGuard = await openTool("MacIntel", "files", true);
  const filePage = fileGuard.page;
  await filePage.waitForFunction(() => typeof window.requestNativeClose === "function");
  await filePage.getByRole("region", { name: "Remote" }).getByText("large.bin", { exact: true }).dblclick();
  await filePage.waitForFunction(() => messages.some(p => p.type === "fs.get"));
  await filePage.evaluate(() => window.requestNativeClose());
  const confirmClose = filePage.getByRole("dialog");
  await confirmClose.getByText(/interrupts active transfers/).waitFor();
  await confirmClose.getByRole("button", { name: "Cancel" }).click();
  await confirmClose.waitFor({ state: "hidden" });
  assert.equal(await filePage.evaluate(() => !!window.didClose || calls.includes("plugin:window|destroy")), false);
  await filePage.evaluate(() => window.requestNativeClose());
  await confirmClose.getByRole("button", { name: "Close window" }).click();
  await filePage.waitForFunction(() => window.didClose === true);
  assert.deepEqual(fileGuard.errors, []);
  await filePage.close();
  const fromDevices = await openTool("MacIntel", "workspace", true, { workspaceFromDevices: true });
  await fromDevices.page.getByRole("button", { name: /Notes/ }).click();
  await fromDevices.page.evaluate(() => relays[0].receive({ type: "app.result", id: "notes", ok: true, message: "App launched" }));
  const launchAction = fromDevices.page.getByRole("button", { name: "Open desktop" }).first();
  await fromDevices.page.getByRole("status").filter({ hasText: "App launched" }).waitFor();
  assert.equal(await fromDevices.page.getByRole("button", { name: "Open desktop", exact: true }).count(), 2);
  await launchAction.click();
  await fromDevices.page.waitForFunction(() => window.desktopOpens === 1 && !window.didClose);
  assert.deepEqual(fromDevices.errors, []);
  await fromDevices.page.close();
  console.log("Tool headers, workspace feedback, touch controls and terminal restart passed.");
  for (const platform of ["MacIntel", "Win32", "Linux x86_64"]) await checkPlatform(platform);
} finally {
  await browser.close();
}
