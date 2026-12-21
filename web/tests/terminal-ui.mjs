// Run after npm run build using the same Playwright setup as stream-ui.mjs.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { readdirSync, readFileSync } from "node:fs";
import { build } from "esbuild";

const { chromium } = createRequire(import.meta.url)("playwright");
const assets = "../server/internal/webui/dist/assets/";
const css = readFileSync(assets + readdirSync(assets).find((name) => /^index-.*\.css$/.test(name)), "utf8");
const fixture = await build({
  bundle: true,
  write: false,
  jsx: "automatic",
  outdir: "out",
  define: { "process.env.NODE_ENV": '"production"', "import.meta.env": "{}" },
  stdin: {
    resolveDir: process.cwd(),
    loader: "jsx",
    contents: `
    import {createRoot} from "react-dom/client";
    import {HeadlessPage} from "./src/pages/HeadlessPage";
    import {setStoredToken} from "./src/lib/api";
    import {setLanguage} from "./src/i18n";
    setStoredToken("fixture");
    setLanguage("en-US");
    const tool = location.search.slice(1).split("=")[0];
    window.relays = [];
    window.messages = [];
    window.WebSocket = class {
      static OPEN = 1;
      readyState = 1;
      constructor(url) {
        const relay = url.includes("/ws/relay");
        if (relay) relays.push(this);
        queueMicrotask(() => {
          this.onopen?.();
          if (!relay) this.onmessage({data: JSON.stringify({type:"ws.ready"})});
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
        if (pkt.type==="workspace.list") this.receive({type:"workspace.list", displays:[], apps:[]});
      }
      close(){this.readyState=3;this.onclose?.();}
    };
    createRoot(document.getElementById("root")).render(<HeadlessPage mode={window.desktop ? "desktop" : "web"} initialTool={tool}
      device={{id:"demo",name:"Demo",os:"darwin"}} onClose={()=>window.didClose=true}/>);
  `,
  },
});
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
async function openTool(platform, tool = "terminal", desktop = false) {
  const page = await browser.newPage({ viewport: { width: 800, height: 480 } });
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
  if (desktop)
    await page.evaluate((platform) => {
      window.desktop = true;
      window.calls = [];
      window.__TAURI_INTERNALS__ = { invoke: async (cmd) => window.calls.push(cmd) };
      Object.defineProperty(navigator, "userAgent", {
        value: platform === "MacIntel" ? "Macintosh" : platform === "Win32" ? "Windows NT" : "Linux",
      });
      Object.defineProperty(navigator, "maxTouchPoints", { value: platform === "Win32" ? 1 : 0 });
    }, platform);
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
      "rgb(9, 9, 11)",
    );
    assert.ok(
      await page
        .locator(".xterm")
        .evaluate((el) => el.getBoundingClientRect().top - el.closest("section").getBoundingClientRect().top >= 10),
    );
  }
  await tab("zsh 1").press("F2");
  await page.getByRole("textbox", { name: "Rename tab" }).press("Escape");
  await tab("zsh 1").waitFor();
  await button("New terminal tab").click();
  await tab("zsh 2").waitFor();
  assert.equal(
    await page.evaluate(
      () => new Set(messages.filter((p) => p.type === "relay.request").map((p) => p.session_id)).size,
    ),
    2,
  );
  await page.keyboard.type("b");
  await page.waitForFunction(() => messages.some((p) => p.type === "pty.input" && p.relay === 1));
  await tab("zsh 1").click();
  await page.keyboard.type("a");
  await page.waitForFunction(() => messages.some((p) => p.type === "pty.input" && p.relay === 0));
  for (const key of ["w", "n", "t"]) await page.keyboard.press("Control+" + key);
  await page.waitForFunction(() =>
    messages
      .filter((p) => p.type === "pty.input" && p.relay === 0)
      .map((p) => atob(p.data))
      .join("")
      .includes("\x17\x0e\x14"),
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
  assert.deepEqual(await page.evaluate(() => relays.map((r) => r.readyState)), [1, 1, 3]);
  await page.evaluate(() => relays[0].close());
  await button("Reconnect").click();
  await page.waitForFunction(() => relays.length === 4 && messages.filter((m) => m.type === "pty.open").length === 4);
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
    "Terminal tab isolation, input, rename, reorder, shortcuts, reconnect, independent windows and close guard passed.",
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
    assert.equal(await page.getByRole("status").count(), 0);
    await page.evaluate(() => relays[0].receive({ type: "app.result", message: "App launched" }));
    await page.getByRole("status").filter({ hasText: "App launched" }).waitFor();
  } else if (tool === "files") {
    await page.getByRole("region", { name: "Remote" }).waitFor();
    assert.equal(await page.getByText("Demo", { exact: true }).count(), 1);
  } else {
    await page.getByRole("tab", { name: "zsh 1" }).waitFor();
    if (windows) await page.getByRole("button", { name: "Ctrl+C" }).waitFor();
    await page.evaluate(() => relays[0].receive({ type: "pty.exit", id: "term_0", code: 0 }));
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
  for (const platform of ["MacIntel", "Linux x86_64"]) {
    for (const tool of ["workspace", "files", "terminal"]) await checkDesktop(platform, tool);
  }
  await checkDesktop("Win32", "terminal");
  console.log("Tool headers, workspace feedback, touch controls and terminal restart passed.");
  for (const platform of ["MacIntel", "Win32", "Linux x86_64"]) await checkPlatform(platform);
} finally {
  await browser.close();
}
