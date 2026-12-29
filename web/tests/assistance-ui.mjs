// Run after npm run build. Exercise the real controller, signaling and
// encrypted transport with a local host fixture. No live desktop is captured.
import assert from "node:assert/strict";
import { buildFixture, launchBrowser, productionCSS } from "./ui-fixture.mjs";

const fixture = await buildFixture(`
  import { createRoot } from "react-dom/client";
  import { useState } from "react";
  import { Assistance } from "./src/components/devices/Assistance";
  import { StreamPage } from "./src/pages/StreamPage";
  import { setStoredToken } from "./src/lib/api";
  import {importEndpoint} from "./src/lib/endpointKey";
  const fixture = "xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8";
  import { RelayKeys } from "./src/lib/secureRelay";
  import { DEFAULT_PREFS } from "./src/lib/prefs";
  import { setLanguage } from "./src/i18n";
  setLanguage("en-US");
  setStoredToken("local-fixture");
  window.messages = [];
  window.addresses = [];
  window.Worker = undefined;
  window.RTCPeerConnection = class { constructor() { throw new Error("unexpected RTC probe"); } };
  window.WebSocket = class {
    static OPEN = 1;
    readyState = 1;
    bufferedAmount = 0;
    constructor(url) {
      addresses.push(url);
      this.id = new URL(url).searchParams.get("session_id");
      if (this.id) window.media = this;
      else window.signal = this;
      queueMicrotask(() => {
        this.onopen?.();
        if (!this.id) this.signal({type:"ws.ready",to:"helper"});
      });
    }
    signal(message) { this.onmessage?.({data:JSON.stringify(message)}); }
    async send(data) {
      if (!this.id) { messages.push(JSON.parse(data)); return; }
      if (!this.keys) {
        this.keys = new RelayKeys();
        const hello = await this.keys.hello();
        await this.keys.accept(data,"desktop/"+this.id,await importEndpoint(fixture),true);
        window.approve = () => this.onmessage({data: hello.buffer});
      } else if (!this.proof) {
        this.proof = await this.keys.open(data,true);
        if (this.proof[0] !== 1) throw new Error("missing proof");
        this.onmessage({data:(await this.keys.seal(Uint8Array.of(1),0x67)).buffer});
      } else {
        const frame = await this.keys.open(data,false);
        window.opened = frame[0] === 3;
      }
    }
    close() { this.readyState = 3; }
  };
  function Demo(){
    const [code,setCode] = useState("");
    if (!code) return <Assistance local={{id:"local",online:true,allow_remote_control:true}} onAssist={setCode}/>;
    return <StreamPage mode="web" device={{id:"assistance",name:"Assistance",os:"desktop"}}
      prefs={DEFAULT_PREFS} iceServers={[]} assistanceCode={code} onDisconnect={() => setCode("")}/>;
  }
  createRoot(document.getElementById("root")).render(<Demo/>);
`, { format:"esm",plugins:[{name:"local-invitation",setup(build) {
    build.onLoad({filter:/pairing\.ts$/},()=>({contents:'export const controllerKey=async()=>null;export const createInvitation=async()=>"assist_1800000000-0123456789abcdef0123456789abcdef.xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8";'}));
  }}] });
const browser = await launchBrowser();
try {
  const page = await browser.newPage();
  page.setDefaultTimeout(6000);
  const errors = [];
  const actions = [];
  const code = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";
  page.on("pageerror", error => errors.push(error.message));
  await page.route("**/*", route => {
    const url = new URL(route.request().url());
    if (url.pathname === "/api/auth/ws-ticket") return route.fulfill({json:{ticket:"local"}});
    if (url.pathname === "/api/devices/local/assistance") {
      const method = route.request().method();
      actions.push(method);
      return route.fulfill({json:{code:method === "POST" ? code : ""}});
    }
    return route.fulfill({contentType:"text/html",body:'<!doctype html><style>'+productionCSS()+'</style><div id="root"></div>'});
  });
  await page.goto("http://localhost/");
  await page.addScriptTag({type:"module",content:fixture.outputFiles[0].text});
  await page.locator("summary").click();
  await page.getByText("New invitation").click();
  await page.getByText(code).waitFor();
  const full = await page.locator("output").innerText();
  await page.getByText("Revoke and end assistance").click();
  await page.getByText(code).waitFor({state:"detached"});
  assert.deepEqual(actions,["POST","DELETE"]);
  await page.getByRole("textbox").fill(full);
  await page.getByText("Offer assistance").click();
  await page.waitForFunction(() => !!window.approve);
  assert.equal(await page.evaluate(() => window.opened),undefined);
  await page.evaluate(() => approve());
  await page.waitForFunction(() => !!window.opened);
  await page.evaluate(() => signal.signal({ type:"host.disconnect", session_id: media.id, from:"assistance" }));
  await page.getByText(/A new code is required/).waitFor();
  assert.equal(await page.getByText("Retry connection").count(),0);
  const requests = await page.evaluate(() => messages.filter(m => m.type === "relay.request"));
  assert.equal(requests.length,1);
  assert.match(requests[0].session_id,/^assist_/);
  assert.deepEqual(requests[0].payload,{code});
  assert.equal(await page.evaluate(() => JSON.stringify([messages,addresses]).includes("xdp1_")),false);
  assert.equal(await page.evaluate(code => JSON.stringify([addresses,localStorage,sessionStorage,location.href]).includes(code),code),false);
  assert.deepEqual(errors,[]);
  console.log("Invitation issue, revoke, approval wait, WebCrypto key confirmation and single-use disconnect passed.");
} finally {
  await browser.close();
}
