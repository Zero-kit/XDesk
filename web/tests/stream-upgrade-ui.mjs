import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { build } from "esbuild";

const { chromium } = createRequire(import.meta.url)("playwright");
const fixture = await build({
  bundle: true,
  write: false,
  jsx: "automatic",
  define: { "process.env.NODE_ENV": '"production"' },
  plugins: [{
    name: "transport-fixture",
    setup(plugin) {
      plugin.onResolve({ filter: /^(\.\.\/lib\/api|\.\.\/lib\/wsRelayPlayer)$/ }, ({ path }) => ({
        path, namespace: "transport-fixture",
      }));
      plugin.onLoad({ filter: /.*/, namespace: "transport-fixture" }, () => ({
        contents: `
          export class SignalingSocket {
            onMessage(handle) { this.handle = handle; }
            connect() { queueMicrotask(() => this.handle({type:"ws.ready"})); }
            close() {}
            send(packet) { window.events.push(packet.type); }
          }
          export class WSRelayPlayer {
            constructor(options) {
              queueMicrotask(() => { options.onOpen(); options.onFrame(); });
            }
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
      import { VideoWatch } from "./src/lib/videoWatch";
      window.events = [];
      window.canUpgrade = true;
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
        clipToastTimerRef: ref(null), relayCanUpgrade: ref(() => window.canUpgrade),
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
      createRoot(document.querySelector("#root")).render(<Demo />);
    `,
  },
});

const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage();
  page.setDefaultTimeout(9000);
  await page.route("**/*", route => route.fulfill({
    contentType: "text/html", body: '<div id="root"></div>',
  }));
  for (const kind of ["turn", "direct"]) {
    await page.goto("http://localhost/?" + kind);
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    await page.locator('[data-mode="ws-relay"][data-state="connected"]').waitFor();
    assert.deepEqual(await page.evaluate(() => events), ["relay.request"]);
    await page.waitForFunction(() => events.includes("probe-checked"));
    if (kind === "direct") {
      await page.locator('[data-mode="p2p"][data-state="connected"]').waitFor();
      assert.ok(await page.evaluate(() => events.includes("relay-closed")));
    } else {
      await page.waitForFunction(() => events.includes("rtc.hangup"));
      assert.ok(await page.locator('[data-mode="ws-relay"][data-state="connected"]').isVisible());
      assert.ok(await page.evaluate(() => !events.includes("relay-closed")));
    }
  }
  console.log("Verified relay first, direct upgrade on decoded video and preserving relay when the candidate requires TURN");
} finally {
  await browser.close();
}
