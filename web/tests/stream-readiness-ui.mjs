// Drive the real StreamPage with independently ordered ICE, video and SCTP events.
import assert from "node:assert/strict";
import { buildFixture, launchBrowser } from "./ui-fixture.mjs";

const fixture = await buildFixture(`
  import { createRoot } from "react-dom/client";
  import { StreamPage } from "./src/pages/StreamPage";
  import { DEFAULT_PREFS } from "./src/lib/prefs";
  import { setLanguage } from "./src/i18n";
  import { setStoredToken } from "./src/lib/api";
  import { importEndpoint } from "./src/lib/endpointKey.ts";
  window.pairKey = () => importEndpoint("xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8");
  setStoredToken("fixture");
  setLanguage("en-US");
  window.keys = [];
  window.resetCount = 0;
  window.offers = 0;
  window.record = raw => {
    if (typeof raw !== "string") return;
    const packet = JSON.parse(raw);
    if (packet.type === "key") keys.push([packet.vk,packet.down]);
    if (packet.type === "input.reset") window.resetCount++;
  };
  window.WebSocket = class {
    static OPEN = 1;
    readyState = 1;
    constructor() {
      window.signal = msg => this.onmessage({data:JSON.stringify(msg)});
      queueMicrotask(() => this.onmessage({data: JSON.stringify({type:"ws.ready",to:"peer"})}));
    }
    close() { this.readyState = 3; this.onclose?.(); }
    send(raw) { if (JSON.parse(raw).type === "rtc.offer") window.offers++; }
  };
  const callbacks = new Map();
  let n = 0;
  HTMLVideoElement.prototype.requestVideoFrameCallback = cb => { callbacks.set(++n,cb); return n; };
  HTMLVideoElement.prototype.cancelVideoFrameCallback = id => callbacks.delete(id);
  HTMLVideoElement.prototype.play = () => Promise.resolve();
  window.MediaStream = class extends MediaStream {
    tracks = [];
    addTrack(track) { this.tracks.push(track); }
    getTracks() { return this.tracks; }
  };
  window.RTCPeerConnection = class {
    connectionState = "new";
    channels = {};
    constructor() { window.peer = this; }
    addTransceiver() { return {}; }
    createDataChannel(label) {
      return this.channels[label] = { readyState:"connecting", send: window.record };
    }
    async createOffer() { return {type:"offer",sdp:"a=rtpmap:42 H264/90000"}; }
    async setLocalDescription() {}
    async getStats() { return new Map(); }
    close() { this.connectionState = "closed"; }
  };
  window.eventOrder = (...names) => {
    for (const name of names) {
      if (name === "video") {
        peer.ontrack({track:{kind:"video",id:"test"}});
        const list = [...callbacks.values()];
        callbacks.clear();
        list.forEach(cb => cb(performance.now(), {presentedFrames:1}));
      } else if (name in peer.channels) {
        const channel = peer.channels[name];
        channel.readyState = "open";
        channel.onopen();
      } else {
        peer.connectionState = name;
        peer.onconnectionstatechange();
      }
    }
  };
  createRoot(document.querySelector("#root")).render(
    <StreamPage mode="web" device={{id:"fixture",name:"Device",os: location.search === "?mobile" ? "Android 14" : "windows"}}
      initialViewOnly={location.search === "?view"} prefs={{...DEFAULT_PREFS,transportMode:"turn",codec:"h264"}}
      iceServers={[]} onDisconnect={()=>{}} />
  );
`, { plugins: [{
  name: "readiness",
  setup(plugin) {
    plugin.onLoad({ filter:/pairing\.ts$/ }, () => ({ contents:"export const controllerKey = async () => window.pairKey()" }));
    plugin.onLoad({ filter:/wsRelayPlayer\.ts$/ }, () => ({ contents:`
      export class WSRelayPlayer {
        constructor(options) {
          window.presentRelay = options.onFrame;
          queueMicrotask(options.onOpen);
        }
        sendCtrl(raw) { window.record(raw); return true; }
        sendInputBinary() { return true; }
        setCanvas() {}
        setAudioEnabled() {}
        close() {}
      }
    ` }));
  },
}] });

const browser = await launchBrowser();
try {
  const page = await browser.newPage();
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  page.setDefaultTimeout(6000);
  await page.route("**/*", route => route.request().url().includes("ws-ticket")
    ? route.fulfill({ json: {ticket:"fixture"} })
    : route.fulfill({ contentType:"text/html", body:'<div id="root"></div>' }));
  const load = async (scenario = "") => {
    await page.goto("http://localhost/?" + scenario);
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    await page.waitForFunction(() => window.offers === 1);
  };
  const dispatch = (...names) => page.evaluate(names => eventOrder(...names), names);
  const ready = page.getByText("Video, keyboard and mouse ready", {exact:true});
  const active = page.getByText("Control ready", {exact:true});
  const pending = page.getByText("Video ready. Connecting keyboard and mouse…", {exact:true});
  const viewing = page.getByText("Video ready. View only", {exact:true});
  const sent = () => page.evaluate(() => window.keys);
  const bothKeys = [[65,true],[65,false],[66,true],[66,false]];

  for (const [first, second] of [["input-rt","ctrl-reliable"], ["ctrl-reliable","input-rt"]]) {
    await load();
    await dispatch("connected","video");
    await pending.waitFor();
    assert.equal(await active.count(), 0);
    await page.keyboard.press("Control+Shift+I");
    assert.equal(await page.locator("footer").count(), 0);
    await dispatch(first);
    await page.keyboard.press("KeyA");
    assert.deepEqual(await sent(), []);
    assert.ok(await pending.isVisible());
    await dispatch(second);
    await ready.waitFor();
    await active.waitFor();
    assert.deepEqual(await sent(), [], "do not replay keystrokes typed while connecting");
    await page.keyboard.press("KeyA");
    await page.keyboard.press("KeyB");
    assert.deepEqual(await sent(), bothKeys, "the first actionable key must be sent exactly once");
    await page.locator("footer").waitFor();
    const resets = await page.evaluate(() => resetCount);
    await dispatch("disconnected");
    await page.getByText("Connection interrupted. Reconnecting…").waitFor();
    assert.equal(await active.count(), 0);
    await page.keyboard.press("KeyC");
    assert.deepEqual(await sent(), bothKeys);
    await dispatch("connected");
    await ready.waitFor();
    assert.equal(await page.evaluate(() => resetCount), resets + 1);
    await page.keyboard.press("KeyD");
    assert.deepEqual(await sent(), [...bothKeys,[68,true],[68,false]]);
  }

  // Fire at the DOM commit itself. An old passive-effect keyboard handler
  // must not survive the first render of the "ready" state.
  await load();
  await page.evaluate(() => {
    const watch = new MutationObserver(() => {
      if (!document.body.textContent.includes("Video, keyboard and mouse ready")) return;
      watch.disconnect();
      for (const type of ["keydown", "keyup"]) {
        window.dispatchEvent(new KeyboardEvent(type, { code:"KeyA", key:"a" }));
      }
    });
    watch.observe(document.body, { childList:true, subtree:true, characterData:true });
    eventOrder("connected","video","ctrl-reliable","input-rt");
  });
  await ready.waitFor();
  assert.deepEqual(await sent(), bothKeys.slice(0,2));

  for (const last of ["connected","video"]) {
    await load();
    await dispatch("input-rt","ctrl-reliable",last === "video" ? "connected" : "video");
    assert.equal(await ready.count(), 0);
    await dispatch(last);
    await ready.waitFor();
  }

  for (const scenario of ["view", "mobile"]) {
    await load(scenario);
    await dispatch("video","connected");
    await viewing.waitFor();
    assert.equal(await active.count(), 0);
    await page.keyboard.press("KeyA");
    assert.deepEqual(await sent(), []);
    if (scenario === "mobile") continue;
    await page.keyboard.press("Control+Alt+V");
    await pending.waitFor();
    await dispatch("ctrl-reliable","input-rt");
    await ready.waitFor();
    await page.keyboard.press("KeyB");
    assert.deepEqual(await sent(), bothKeys.slice(2));
  }

  for (const failure of ["close","timeout"]) {
    await load();
    await dispatch("connected","video","ctrl-reliable");
    await pending.waitFor();
    if (failure === "close") await page.evaluate(() => peer.channels["input-rt"].onclose());
    await page.waitForFunction(() => !!window.presentRelay);
    await dispatch("input-rt"); // Late direct callbacks cannot activate the relay.
    assert.equal(await ready.count(), 0);
    await page.evaluate(() => window.presentRelay());
    await ready.waitFor();
    await page.keyboard.press("KeyA");
    assert.deepEqual(await sent(), bothKeys.slice(0,2));
  }
  for (const [msg, hint] of [
    [{type:"rtc.error", error:"host_remote_control_disabled"}, /open Local Host and allow this account/],
    [{type:"host.disconnect", from:"fixture"}, /Check with the remote user/],
    [{type:"rtc.error", error:"device_not_found"}, /Verify the server address and account/],
  ]) {
    await load();
    await dispatch("connected", "video");
    await pending.waitFor();
    await page.evaluate(msg => signal(msg), msg);
    await page.getByText(hint).waitFor();
    await dispatch("connected", "video", "ctrl-reliable", "input-rt");
    await page.keyboard.press("KeyA");
    assert.deepEqual(await sent(), []);
    assert.equal(await ready.count(), 0);
    assert.equal(await page.evaluate(() => offers), 1);
    await page.getByRole("button", { name: "Retry connection" }).click();
    await page.waitForFunction(() => offers === 2);
    await dispatch("connected", "video", "ctrl-reliable", "input-rt");
    await ready.waitFor();
    await page.keyboard.press("KeyA");
    assert.deepEqual(await sent(), bothKeys.slice(0,2));
  }
  await load();
  await page.evaluate(() => signal({type:"rtc.error", error:"target_offline"}));
  await page.getByText(/Check that the remote computer is on/).waitFor();
  await page.waitForFunction(() => offers === 2);
  await dispatch("connected", "video", "ctrl-reliable", "input-rt");
  await ready.waitFor();
  await page.keyboard.press("KeyA");
  assert.deepEqual(await sent(), bothKeys.slice(0,2));
  assert.deepEqual(errors, []);
  console.log("RTC first-key delivery, event ordering, view-only, host failure guidance, offline retry and relay fallback passed.");
} finally {
  await browser.close();
}
