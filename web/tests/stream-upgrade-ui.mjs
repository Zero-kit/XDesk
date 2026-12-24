import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { build } from "esbuild";

const { chromium } = createRequire(import.meta.url)("playwright");
const fixture = await build({
  bundle: true,
  write: false,
  jsx: "automatic",
  define: { "process.env.NODE_ENV": '"production"', "import.meta.env": "{}" },
  plugins: [{
    name: "transport-fixture",
    setup(plugin) {
      plugin.onResolve({ filter: /^(\.\.\/lib\/api|\.\.\/lib\/wsRelayPlayer)$/ }, ({ path }) => ({
        path, namespace: "transport-fixture",
      }));
      plugin.onLoad({ filter: /.*/, namespace: "transport-fixture" }, () => ({
        contents: `
          export const PROTOCOL_VERSION = 1;
          export class SignalingSocket {
            onMessage(handle) { this.handle = handle; }
            connect() { queueMicrotask(() => this.handle({type:"ws.ready"})); }
            close() {}
            send(packet) { window.events.push(packet.type); }
          }
          export class WSRelayPlayer {
            constructor(options) {
              window.receiveControl = packet => options.onControlMessage(JSON.stringify(packet));
              queueMicrotask(() => { options.onOpen(); options.onFrame(); });
            }
            sendCtrl(raw) { window.controlPackets.push(JSON.parse(raw)); return true; }
            sendInputBinary() { window.controlPackets.push({type:"input-rt"}); }
            setCanvas() {}
            setAudioEnabled() {}
            close() { window.events.push("relay-closed"); }
          }
        `,
      }));
    },
  }],
  stdin: {
    resolveDir: process.cwd(), loader: "jsx", contents: `
      import { createRoot } from "react-dom/client";
      import { useRef, useState } from "react";
      import { useStreamConnection } from "./src/hooks/useStreamConnection";
      import { StreamPage } from "./src/pages/StreamPage";
      import { DEFAULT_PREFS } from "./src/lib/prefs";
      import { setLanguage } from "./src/i18n";
      import { VideoWatch } from "./src/lib/videoWatch";
      setLanguage("en-US");
      window.events = [];
      window.controlPackets = [];
      window.canUpgrade = location.search !== "?busy";
      window.VideoDecoder ??= class {};
      HTMLVideoElement.prototype.requestVideoFrameCallback = function (callback) {
        return setTimeout(() => callback(performance.now()), 16);
      };
      HTMLVideoElement.prototype.play = () => Promise.resolve();
      const realStream = MediaStream;
      window.MediaStream = class extends realStream {
        tracks = [];
        addTrack(track) { this.tracks.push(track); }
        getTracks() { return this.tracks; }
      };
      window.RTCPeerConnection = class {
        connectionState = "new";
        addTransceiver() { return {}; }
        createDataChannel() { return { readyState: "open", send() {} }; }
        async createOffer() { return {type:"offer", sdp:""}; }
        async setLocalDescription() {
          window.failDirect = () => {
            this.connectionState = "failed";
            this.onconnectionstatechange?.();
          };
          setTimeout(() => this.ontrack?.({track:{kind:"video",id:"test"}}), 20);
        }
        async getStats() {
          events.push("probe-checked");
          return new Map([
            ["transport",{type:"transport",selectedCandidatePairId:"pair"}],
            ["pair",{localCandidateId:"local",remoteCandidateId:"remote"}],
            ["local",{candidateType:"host"}],
            ["remote",{candidateType: location.search === "?turn" ? "relay" : "srflx"}],
          ]);
        }
        close() {}
      };
      const ref = current => ({ current });
      const shared = {
        iceServers: [], transportPrefRef: ref("auto"), codecPrefRef: ref("auto"),
        userCeilingQualityRef: ref("original"), requestedQualityRef: ref("original"),
        abrStateRef: ref(null), audioEnabledRef: ref(false), audioOn: false,
        transportModeRef: ref("p2p"), pcRef: ref(null), inputRtRef: ref(null),
        ctrlChRef: ref(null), socketRef: ref(null), wsRelayRef: ref(null),
        sessionIdRef: ref(""), watchRef: ref(new VideoWatch()), mediaBytesRef: ref(0),
        clipToastTimerRef: ref(null), relayCanProbe: ref(() => true), relayCanUpgrade: ref(() => window.canUpgrade),
        retryRef: ref({cancel(){}, reset(){}}),
        setConnStage(){}, setConnError(){}, setAudioHint(){}, setAudioOn(){},
        setStats(){}, resetReportedState(){}, sendCtrl(){ return true; },
        sendStreamPrefs(){ return true; }, handleControlMessage(){},
      };
      function Demo() {
        const videoRef = useRef(null), canvasRef = useRef(null);
        const [transportMode, setTransportMode] = useState("p2p");
        const [state, setConnState] = useState("connecting");
        useStreamConnection({
          ...shared, deviceId:"fixture", transportMode, setTransportMode, setConnState,
          videoRef, canvasRef,
          presented() {
            shared.watchRef.current.show(performance.now());
            setConnState("connected");
          },
        });
        return <div data-mode={transportMode} data-state={state}>
          <video ref={videoRef} /><canvas ref={canvasRef} />
        </div>;
      }
      createRoot(document.querySelector("#root")).render(location.search === "?view" ? (
        <StreamPage mode="web" device={{id:"fixture", name:"Windows PC", os:"windows"}} initialViewOnly
          prefs={{...DEFAULT_PREFS, transportMode:"ws-relay", codec:"h264"}} iceServers={[]} onDisconnect={() => {}} />
      ) : <Demo />);
    `,
  },
});

const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage();
  page.setDefaultTimeout(9000);
  await page.context().route("**/*", route => route.fulfill({
    contentType: "text/html", body: '<div id="root"></div>',
  }));
  for (const kind of ["turn", "direct", "fallback", "busy"]) {
    await page.goto("http://localhost/?" + kind);
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    await page.locator('[data-mode="ws-relay"][data-state="connected"]').waitFor();
    assert.deepEqual(await page.evaluate(() => events), ["relay.request"]);
    if (kind === "busy") {
      await page.waitForFunction(() => events.includes("rtc.offer"));
      assert.ok(await page.locator('[data-mode="ws-relay"][data-state="connected"]').isVisible());
      await page.evaluate(() => { window.canUpgrade = true; });
    }
    await page.waitForFunction(() => events.includes("probe-checked"));
    if (kind !== "turn") {
      await page.locator('[data-mode="p2p"][data-state="connected"]').waitFor();
      assert.ok(await page.evaluate(() => controlPackets.some(packet => packet.type === "stream.standby" && packet.standby)));
      assert.ok(await page.evaluate(() => !events.includes("relay-closed")));
      if (kind === "fallback") {
        await page.evaluate(() => failDirect());
        await page.locator('[data-mode="ws-relay"][data-state="connected"]').waitFor();
        assert.ok(await page.evaluate(() => controlPackets.some(packet => packet.type === "stream.standby" && packet.standby === false)));
        assert.ok(await page.evaluate(() => !events.includes("relay-closed")));
      } else {
        await page.waitForFunction(() => events.includes("relay-closed"));
      }
    } else {
      await page.waitForFunction(() => events.includes("rtc.hangup"));
      assert.ok(await page.locator('[data-mode="ws-relay"][data-state="connected"]').isVisible());
      assert.ok(await page.evaluate(() => !events.includes("relay-closed")));
    }
  }
  await page.goto("http://localhost/?view");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => controlPackets.some(packet => packet.type === "stream.prefs"));
  assert.deepEqual(await page.evaluate(() => controlPackets.filter(packet => packet.type === "stream.prefs").map(p => p.remote_cursor)), [false]);
  const stage = page.locator("#root > div").first();
  assert.equal(await stage.evaluate(el => getComputedStyle(el).cursor), "default");
  await stage.dispatchEvent("mousedown", { button: 0 });
  await stage.dispatchEvent("mouseup", { button: 0 });
  await stage.dispatchEvent("wheel", { deltaY: 30 });
  await page.keyboard.press("KeyA");
  assert.ok(await page.evaluate(() => controlPackets.every(packet => ["stream.prefs", "stream.visibility"].includes(packet.type))));
  const button = name => page.getByRole("button", { name, exact: true });
  assert.equal(await button("Send key combos").count(), 0);
  await button("Expand viewing settings").click();
  assert.ok(await button("Screenshot").isEnabled());
  assert.ok(await button("Refresh video").isEnabled());
  assert.equal(await button("Clipboard").count(), 0);
  const cursor = page.getByRole("tablist", { name: "Cursor", exact: true });
  await cursor.getByRole("tab", { name: "Remote", exact: true }).click();
  assert.equal(await page.evaluate(() => controlPackets.at(-1).remote_cursor), true);
  assert.equal(await stage.evaluate(el => getComputedStyle(el).cursor), "none");
  await cursor.getByRole("tab", { name: "Local", exact: true }).click();
  assert.equal(await page.evaluate(() => controlPackets.at(-1).remote_cursor), false);
  assert.equal(await stage.evaluate(el => getComputedStyle(el).cursor), "default");
  await page.getByRole("button", { name: /View only · Resume control/ }).click();
  await button("Send key combos").waitFor();
  await button("View only").click();
  await button("Send key combos").waitFor({ state: "hidden" });
  assert.equal(await stage.evaluate(el => getComputedStyle(el).cursor), "default");
  assert.equal(await page.evaluate(() => controlPackets.filter(p => p.remote_cursor !== undefined).length), 3);
  await page.evaluate(() => receiveControl({
    type: "displays.list", active_id: 1,
    displays: [{ id: 1, name: "Primary", is_main: true }, { id: 2, name: "Second display" }],
  }));
  await button("Select a display or open in a new window").click();
  const popup = page.waitForEvent("popup");
  await button(/Open this display in a new window/).nth(1).click();
  const detached = await popup;
  await detached.waitForURL(url => url.searchParams.get("stream") === "fixture");
  const detachedParams = new URL(detached.url()).searchParams;
  assert.equal(detachedParams.get("display"), "2");
  assert.equal(detachedParams.get("secondary"), "1");
  assert.equal(detachedParams.get("view"), "1");
  await detached.close();
  console.log("Verified view-only input blocking, visible local pointer, optional remote pointer and viewing tools");
  console.log("Verified relay first, direct upgrade on decoded video and preserving relay when the candidate requires TURN");
} finally {
  await browser.close();
}
