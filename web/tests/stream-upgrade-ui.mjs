// Run after npm run build with the same Playwright setup as stream-ui.mjs.
import assert from "node:assert/strict";
import { buildFixture, launchBrowser, productionCSS } from "./ui-fixture.mjs";

const transportOptions = {
  plugins: [{
    name: "transport-fixture",
    setup(plugin) {
      plugin.onLoad({filter:/pairing\.ts$/},()=>({contents:"export const controllerKey = async () => window.pairKey()"}));
      plugin.onResolve({ filter: /^\.\.\/lib\/wsRelayPlayer$/ }, ({ path }) => ({
        path, namespace: "transport-fixture",
      }));
      plugin.onLoad({ filter: /.*/, namespace: "transport-fixture" }, () => ({
        contents: `
          export class WSRelayPlayer {
            constructor(options) {
              window.receiveControl = packet => options.onControlMessage(JSON.stringify(packet));
              window.receiveStats = sample => options.onStats(sample);
              window.chromaDecodeFailed = () => options.onChromaFailure();
              queueMicrotask(() => {
                options.onOpen();
                if (window.holdRelayFrame) window.presentRelay = options.onFrame;
                else options.onFrame();
              });
            }
            sendCtrl(raw) { window.controlPackets.push(JSON.parse(raw)); return true; }
            sendInputBinary(bytes) { window.controlPackets.push({type:"input-rt", code:bytes[0]}); return true; }
            setCanvas() {}
            setAudioEnabled() {}
            close() { window.events.push("relay-closed"); }
          }
        `,
      }));
    },
  }],
};
const fixture = await buildFixture(`
      import { createRoot } from "react-dom/profiling";
      import { Profiler, useRef, useState } from "react";
      import { useStreamConnection } from "./src/hooks/useStreamConnection";
      import { StreamPage } from "./src/pages/StreamPage";
      import { DEFAULT_PREFS } from "./src/lib/prefs";
      import { setLanguage } from "./src/i18n";
      import { VideoWatch } from "./src/lib/videoWatch";
      import { setStoredToken } from "./src/lib/api";
      import { accountSyncOwner, openAccountSync } from "./src/lib/accountSync";
      import { importEndpoint, endpointBits } from "./src/lib/endpointKey.ts";
      window.pairKey = () => importEndpoint("xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8");
      setStoredToken("fixture");
      if (location.search === "?view") {
        openAccountSync(location.origin, "viewer", {
          fetch: async () => ({ sync_rev: 1, preferences: {}, device_preferences: [] }),
        });
        window.latencies = [];
        window.recent = new BroadcastChannel("xdesk.latency." + accountSyncOwner());
        recent.onmessage = e => latencies.push(e.data.ms);
      }
      window.WebSocket = class {
        static OPEN = 1;
        readyState = 1;
        constructor(url) {
          const greeting = location.search === "?missing" ? {type:"ws.ready"} :
            location.search === "?invalid" ? {type:"ws.ready",to:0} :
            location.search === "?premature" ? {type:"rtc.offer",to:"peer"} : {type:"ws.ready",to:"peer"};
          queueMicrotask(() => this.onmessage({data: JSON.stringify(greeting)}));
        }
        close() { this.readyState = 3; this.onclose?.(); }
        async send(raw) {
          const msg = JSON.parse(raw);
          window.events.push(msg.type);
          if (msg.type === "relay.request") window.lastRelay = msg.payload;
          if (msg.type === "rtc.hangup") window.lastHangup = msg;
          if (msg.type === "rtc.offer") window.directSession = msg.session_id;
          if (msg.type === "rtc.offer") {
            const bytes = Uint8Array.from(atob(msg.payload.sealed),c => c.charCodeAt(0));
            const key = await crypto.subtle.importKey("raw", await endpointBits(await pairKey(),"signal"),"AES-GCM",false,["decrypt"]);
            const plain = await crypto.subtle.decrypt({
              name:"AES-GCM", iv:bytes.slice(0,12),
              additionalData:new TextEncoder().encode("XDesk signal v1/rtc.offer/"+msg.session_id),
            },key,bytes.slice(12));
            window.lastOffer = JSON.parse(new TextDecoder().decode(plain));
            offers.push(lastOffer.codec);
          }
        }
      };
      setLanguage("en-US");
      window.events = [];
      window.streamRenders = 0;
      window.offers = [];
      window.controlPackets = [];
      window.canUpgrade = location.search !== "?busy";
      window.VideoDecoder ??= class {};
      HTMLVideoElement.prototype.requestVideoFrameCallback = function (callback) {
        if (location.search === "?stall") {
          window.showFirstFrame = callback;
          return 0;
        }
        if (location.search === "?direct" && window.deliveredFrame) return 0;
        window.deliveredFrame = true;
        return setTimeout(() => callback(performance.now()), 16);
      };
      HTMLVideoElement.prototype.play = () => Promise.resolve();
      const realStream = MediaStream;
      window.MediaStream = class extends realStream {
        tracks = [];
        addTrack(track) { this.tracks.push(track); }
        getTracks() { return this.tracks; }
      };
      window.RTCRtpReceiver = class {
        static getCapabilities() { return {codecs:["H264","H265","AV1"].map(name=>({mimeType:"video/"+name}))}; }
      };
      window.RTCPeerConnection = class {
        connectionState = "new";
        videoCaps = RTCRtpReceiver.getCapabilities().codecs;
        addTransceiver(kind) {
          return kind === "video" ? {setCodecPreferences: caps => { this.videoCaps = caps; }} : {};
        }
        createDataChannel(label) {
          const channel = { readyState: "open", send(raw) {
            if (location.search !== "?rtc-444" || typeof raw !== "string") return;
            const msg = JSON.parse(raw);
            if (msg.type === "abr.telemetry") (window.feedback ??= []).push([msg.rtt_ms, window.reads]);
          } };
          if (label === "ctrl-reliable") this.ctrl = channel;
          if (location.search === "?direct") {
            channel.readyState = "connecting";
            setTimeout(() => {
              channel.readyState = "open";
              channel.onopen?.();
            }, label === "ctrl-reliable" ? 100 : 160);
          }
          return channel;
        }
        async createOffer() {
          return {type:"offer", sdp:this.videoCaps.map((c,i) =>
            "a=rtpmap:"+(42+i)+" "+c.mimeType.split("/")[1]+"/90000").join("\\r\\n")};
        }
        async setLocalDescription() {
          window.receiveRTC = packet => this.ctrl.onmessage({data:JSON.stringify(packet)});
          window.failDirect = () => {
            this.connectionState = "failed";
            this.onconnectionstatechange?.();
          };
          setTimeout(() => {
            if (location.search === "?av1-retry" && offers.length === 1) {
              this.ctrl.onmessage({ data: JSON.stringify({type:"host.status",status:"error",error:"av1_unavailable"}) });
              return;
            }
            this.connectionState = "connected";
            this.onconnectionstatechange?.();
            this.ontrack?.({track:{kind:"video",id:"test"}});
          }, 20);
        }
        async getStats() {
          if (this.connectionState === "connected") events.push("probe-checked");
          if (location.search === "?rtc-444") {
            window.reads = (window.reads ?? 0) + 1;
            await new Promise(resolve => setTimeout(resolve, 35));
          }
          return new Map([
            ...(window.reads ? [["video", {id:"video", type:"inbound-rtp", kind:"video", timestamp:1000 * reads,
              framesReceived:150 * reads, framesDecoded:144 * reads, framesRendered:60 * reads, bytesReceived:2048 * reads}]] : []),
            ["transport",{type:"transport",selectedCandidatePairId:"pair"}],
            ["pair",{localCandidateId:"local",remoteCandidateId:"remote",currentRoundTripTime:window.reads ? 0.028 : undefined}],
            ["local",{candidateType:"host"}],
            ["remote",{candidateType: location.search === "?turn" ? "relay" : "srflx"}],
          ]);
        }
        close() {}
      };
      const ref = current => ({ current });
      const shared = {
        iceServers: [], fixedProfile: false, chroma444Ref: ref(false), transportPrefRef: ref("auto"), codecPrefRef: ref(location.search === "?av1-retry" ? "av1" : "auto"),
        setRecovering(value) { window.restoring = value; }, audioEnabledRef: ref(false), audioOn: false,
        transportModeRef: ref("p2p"), pcRef: ref(null), inputRtRef: ref(null),
        ctrlChRef: ref(null), socketRef: ref(null), wsRelayRef: ref(null),
        sessionIdRef: ref(""), watchRef: ref(new VideoWatch()), mediaBytesRef: ref(0),
        clipToastTimerRef: ref(null), relayCanUpgrade: ref(() => window.canUpgrade),
        retryRef: ref({cancel(){}, reset(){}}),
        setConnStage(){}, setConnError(){}, setAudioHint(){}, setAudioOn(){},
        pendingCodecProbe: ref(null), relayPreferences: () => ({type:"stream.prefs"}), autoAV1: () => false, codecs: ref({}),
        setStats(){}, resetReportedState(){}, cancelPendingPaste(){}, sendCtrl(){ return true; },
        sendStreamPrefs(){ return true; }, handleControlMessage(){}, onChromaFailure(){return false;},
      };
      if (location.search === "?relay-stall") {
        window.holdRelayFrame = true;
        window.canUpgrade = false;
        window.relayStall = () => {
          const watch = shared.watchRef.current = new VideoWatch();
          watch.start(performance.now() - 6500);
        };
      }
      if (location.search === "?stall") {
        shared.transportPrefRef.current = "turn";
        shared.chroma444Ref.current = true;
        shared.sendCtrl = raw => { controlPackets.push(JSON.parse(raw)); return true; };
        shared.onChromaFailure = () => { events.push("chroma.failed"); return true; };
        window.stall = received => {
          const watch = shared.watchRef.current = new VideoWatch();
          watch.start(performance.now() - 6500);
          if (received) watch.packet(performance.now() - 6100);
        };
      }
      function Demo() {
        const videoRef = useRef(null), canvasRef = useRef(null);
        const [transportMode, setTransportMode] = useState("p2p");
        const [state, setConnState] = useState("connecting");
        const [monitorTarget, setMonitorTarget] = useState("initial");
        window.setMonitorTarget = setMonitorTarget;
        useStreamConnection({
          ...shared, stopMic: () => { window.micStops = (window.micStops || 0) + 1; }, deviceId:"fixture", transportMode, setTransportMode, setConnState,
          sendCtrl(raw) {
            if (location.search === "?stall") window.lastMonitorTarget = monitorTarget;
            return shared.sendCtrl(raw);
          },
          videoRef, canvasRef,
          presented() {
            shared.watchRef.current.show(performance.now());
            setConnState("connected");
          },
        });
        return <div data-mode={transportMode} data-state={state} data-monitor-target={monitorTarget}>
          <video ref={videoRef} /><canvas ref={canvasRef} />
        </div>;
      }
      function LateMobile() {
        const [os, setOs] = useState("");
        window.identifyHost = () => setOs("Android 14");
        return <StreamPage mode="web" device={{id:"fixture", name:"Device", os}} initialViewOnly
          prefs={{...DEFAULT_PREFS, transportMode:"auto", codec:"h264"}} iceServers={[]} onDisconnect={() => {}} />;
      }
      const fixed = location.search.startsWith("?mobile");
      const rtc444 = location.search === "?rtc-444";
      const autoAV1 = location.search.startsWith("?auto-av1");
      if (autoAV1) Object.defineProperty(navigator, "mediaCapabilities", {value:{
        decodingInfo: async ({video}) => ({supported:true, smooth:video.framerate <= 120, powerEfficient:true}),
      }});
      if (autoAV1) window.VideoDecoder = class {
        static async isConfigSupported(config) {
          await new Promise(resolve => setTimeout(resolve, 12));
          return {supported:config.hardwareAcceleration === "prefer-hardware"};
        }
      };
      const blackout = location.search === "?blackout";
      const restricted = location.search === "?restricted";
      createRoot(document.querySelector("#root")).render(location.search === "?unknown" ? <LateMobile /> : autoAV1 || blackout || restricted || ["?view", "?mobile", "?mobile-auto", "?rtc-444", "?chroma", "?overlay"].includes(location.search) ? (
        <Profiler id="stream" onRender={() => window.streamRenders++}>
          <StreamPage mode="web" device={{id:"fixture", name:"Device", files_available: restricted ? false : undefined,
              os: fixed ? "Android 14" : blackout ? "darwin" : location.search === "?overlay" ? "linux" : "windows"}}
            initialViewOnly={!blackout && !restricted && location.search !== "?overlay"}
            prefs={{...DEFAULT_PREFS, fpsCap:autoAV1 ? (location.search.endsWith("-144") ? 144 : 120) : 30,
              videoLimitKbps:autoAV1 ? 0 : 1500, quality:location.search === "?auto-av1-network" ? "original" : "balanced",
              transportMode:rtc444 || location.search === "?auto-av1-turn" ? "turn" : blackout || location.search === "?mobile-auto" ? "auto" : "ws-relay",
              chroma:rtc444 || fixed ? "444" : "420", codec:autoAV1 ? "auto" : "h264"}} iceServers={[]} onDisconnect={() => {}}
            onDevicePrefsChange={change => { window.savedChroma = change.chroma; }} />
        </Profiler>
      ) : <Demo />);
    `, transportOptions);

async function checkTouchLayout(browser) {
  const css = productionCSS();
  const page = await browser.newPage({
    viewport: { width: 375, height: 740 }, hasTouch: true, isMobile: true, reducedMotion: "reduce",
  });
  page.setDefaultTimeout(5000);
  await page.clock.install();
  await page.route("**/*", route => route.request().url().includes("ws-ticket")
    ? route.fulfill({ json: { ticket: "fixture" } })
    : route.fulfill({ contentType: "text/html", body:
      `<!doctype html><html lang="en"><meta name="viewport" content="width=device-width,initial-scale=1"><style>${css}</style><div id="root"></div></html>` }));
  await page.goto("http://localhost/?overlay");
  await page.evaluate(() => {
    localStorage.setItem("xdesk.metrics.mode", "full");
    localStorage.setItem("xdesk.metrics.corner", "top-right");
  });
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  const button = name => page.getByRole("button", { name, exact: true });
  await button("Got it").waitFor();
  await page.keyboard.press("Control+Shift+I");
  await page.locator("footer").waitFor();
  await page.locator("#root > div").evaluate(stage => {
    const dataTransfer = new DataTransfer();
    dataTransfer.items.add(new File(["layout"], "layout.txt"));
    stage.dispatchEvent(new DragEvent("drop", { bubbles: true, dataTransfer }));
  });
  const tray = page.locator("[data-transfer-tray]");
  await tray.waitFor();
  const touch = page.locator("[data-touch-controls]");
  const checkPanels = async (showingToast = false) => {
    const smallKeys = await touch.locator("button").evaluateAll(keys => keys.filter(key => {
      const { width, height } = key.getBoundingClientRect();
      return width < 36 || height < 36;
    }).map(key => key.ariaLabel || key.textContent));
    assert.deepEqual(smallKeys, [], "Touch shortcuts must have at least 36×36 px targets.");
    const panels = await page.evaluate(toast => {
      const selectors = ["[data-stream-toolbar]", "footer > :first-child", "[data-transfer-tray]", toast ? "[data-stream-toast]" : "[data-stream-hint]", "[data-touch-controls]"];
      return selectors.map(selector => {
        const el = document.querySelector(selector);
        const { left, right, top, bottom, height } = el.getBoundingClientRect();
        const hit = document.elementFromPoint((left + right) / 2, top + 16);
        return { selector, left, right, top, bottom, height, hit: el.contains(hit) };
      });
    }, showingToast);
    const { width, height } = page.viewportSize();
    for (const [i, p] of panels.entries()) {
      const accessible = p.selector === "[data-stream-toast]" ? p.height >= 16 : p.hit && p.height >= 32;
      assert.ok(accessible && p.left >= 0 && p.top >= 0 && p.right <= width && p.bottom <= height, JSON.stringify(p));
      for (const q of panels.slice(i + 1)) {
        assert.ok(p.right <= q.left || p.left >= q.right || p.bottom <= q.top || p.top >= q.bottom,
          `Overlapping panels at ${width}×${height}: ${JSON.stringify([p, q])}`);
      }
    }
  };
  await checkPanels();
  assert.equal(await button("Keyboard").getAttribute("aria-expanded"), "false");
  await button("Keyboard").tap();
  const keyboard = touch.getByRole("textbox", { name: "Keyboard" });
  await keyboard.waitFor();
  assert.ok(await keyboard.evaluate(el => el === document.activeElement));
  assert.equal(await button("Keyboard").getAttribute("aria-expanded"), "true");
  assert.equal(await button("Paste").getAttribute("aria-pressed"), "false");
  await button("Paste").tap();
  const typeDirect = touch.getByRole("button", { name: "Type", exact: true, pressed: true });
  await typeDirect.tap();
  await button("Expand tools and quality settings").tap();
  assert.equal(await button("Virtual keys").getAttribute("aria-expanded"), "true");
  assert.equal(await button("Performance").getAttribute("aria-pressed"), "true");
  await checkPanels();
  await page.setViewportSize({ width: 740, height: 375 });
  await checkPanels();
  assert.ok(await page.evaluate(() => document.elementFromPoint(120, 160)?.matches(".stream-stage")),
    "Blank space between the panels must still accept remote input.");
  const metrics = page.locator("footer button").first();
  for (const [corner, x, y] of [["top-left", 20, 20], ["bottom-right", 720, 350], ["bottom-left", 20, 350]]) {
    const r = await metrics.boundingBox();
    await page.mouse.move(r.x + 20, r.y + 15);
    await page.mouse.down();
    await page.mouse.move(x, y, { steps: 4 });
    await page.mouse.up();
    await page.locator(`footer[data-corner="${corner}"]`).waitFor();
    await checkPanels();
  }
  await metrics.tap();
  await page.locator('footer button[aria-expanded="false"]').waitFor();
  await checkPanels();
  await page.setViewportSize({ width: 320, height: 260 });
  await checkPanels();
  await metrics.tap();
  await page.locator('footer button[aria-expanded="true"]').waitFor();
  await checkPanels();
  await keyboard.tap();
  assert.ok(await keyboard.evaluate(el => el === document.activeElement));
  assert.equal(await button("Trackpad").getAttribute("aria-pressed"), "true");
  await button("Trackpad").tap();
  assert.equal(await button("Direct touch").getAttribute("aria-pressed"), "false");
  await button("Direct touch").tap();
  await page.locator("[data-stream-toast]").waitFor();
  await button("Got it").waitFor({ state: "hidden" });
  await checkPanels(true);
  await page.clock.fastForward(2600);
  await button("Got it").waitFor();
  await button("Keyboard").tap();
  await keyboard.waitFor({ state: "hidden" });
  await checkPanels();
  await button("Keyboard").tap();
  await keyboard.waitFor();
  await checkPanels();
  await button("Got it").tap();
  await button("Power").tap();
  await page.getByRole("menuitem", { name: /Restart/ }).tap();
  await button("Restart now").waitFor();
  assert.ok(await tray.evaluate(el => {
    const r = el.getBoundingClientRect();
    return !!document.elementFromPoint(r.left + 12, r.top + 12)?.closest("[data-stream-local-input]");
  }), "The confirmation dialog or its backdrop must cover the transfer queue.");
  await button("Cancel").tap();
  await page.setViewportSize({ width: 375, height: 740 });
  await button("Hide").tap();
  const handle = button("Show controls");
  await handle.waitFor();
  await page.clock.fastForward(4600);
  const box = await handle.boundingBox();
  assert.ok(box.y >= 0 && box.height >= 40, "The idle toolbar handle must remain tappable.");
  await handle.tap();
  await page.locator("[data-stream-toolbar]").waitFor();
  await page.close();
  console.log("Mobile stream controls, keyboard, hint, metrics, transfer queue and modal stacking passed.");
}

const browser = await launchBrowser();
try {
  await checkTouchLayout(browser);
  const page = await browser.newPage();
  page.setDefaultTimeout(9000);
  await page.context().route("**/*", route => route.request().url().includes("ws-ticket")
    ? route.fulfill({json: {ticket: "fixture"}})
    : route.fulfill({contentType: "text/html", body: '<div id="root"></div>'}));
  for (const kind of ["mobile-auto", "rtc-444"]) {
    await page.goto("http://localhost/?" + kind);
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    await page.waitForFunction(() => events.length > 0);
    assert.equal(await page.evaluate(() => events[0]), "rtc.offer", "fixed shares must try direct RTC before relay");
    const payload = await page.evaluate(() => lastOffer);
    if (kind === "mobile-auto") {
      assert.match(payload.sdp, /H265\/90000/);
      assert.match(payload.sdp, /AV1\/90000/);
      assert.notEqual(payload.chroma_444, true);
    } else {
      assert.equal(payload.codec, "h264");
      assert.equal(payload.chroma_444, true);
      await page.waitForFunction(() => window.feedback?.length);
      assert.deepEqual(await page.evaluate(() => feedback), [[28, 1]], "send the current RTC reading in its own poll");
      await page.keyboard.press("Control+Shift+I");
      const panel = page.locator("footer");
      await panel.getByText("Presented 60 FPS", { exact: true }).waitFor();
      await panel.locator("button").click();
      for (const [label, fps] of [["Received", "150"], ["Decoded", "144"]]) {
        await panel.locator("dl div").filter({ hasText: label }).getByText(fps, { exact: true }).waitFor();
      }
      await panel.getByText("60 FPS", { exact: true }).waitFor();
      await panel.locator("button").first().click();
      await page.keyboard.press("Control+Shift+I");
      await page.waitForFunction(() => reads >= 2);
      await page.waitForTimeout(100);
      assert.equal(await page.evaluate(() => feedback.length), 1, "never replay a cached RTT");
      const previous = await page.evaluate(() => {
        Object.defineProperty(document, "hidden", {value:true, configurable:true});
        document.dispatchEvent(new Event("visibilitychange"));
        delete document.hidden;
        document.dispatchEvent(new Event("visibilitychange"));
        return reads;
      });
      await page.waitForFunction(n => reads > n, previous);
      await page.waitForTimeout(100);
      assert.equal(await page.evaluate(() => feedback.length), 1, "resuming does not refresh the same ICE response");
    }
  }
  for (const transport of ["ws", "turn"]) {
    await page.goto("http://localhost/?auto-av1-" + transport);
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    await page.waitForFunction(() => window.lastRelay || window.lastOffer);
    const payload = await page.evaluate(() => window.lastRelay || window.lastOffer);
    assert.equal(payload.codec, "av1");
    assert.equal(payload.auto_av1, true);
    if (transport === "ws") {
      assert.equal(payload.fps_cap, 120);
      await page.evaluate(() => receiveControl({type:"stream.metrics",av1_overloaded:true}));
      assert.equal(await page.evaluate(() => controlPackets.at(-1).codec), "h265");
      assert.equal(await page.evaluate(() => controlPackets.at(-1).fps_cap), 120);
      assert.equal(await page.evaluate(() => controlPackets.at(-1).auto_av1), false);
    } else {
      await page.waitForFunction(() => events.includes("rtc.offer") && events.includes("probe-checked"));
      await page.evaluate(() => receiveRTC({type:"stream.metrics",av1_overloaded:true}));
      await page.waitForFunction(() => offers.length >= 2);
      assert.deepEqual(await page.evaluate(() => offers), ["av1", "h265"]);
    }
  }
  await page.goto("http://localhost/?auto-av1-144");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => window.lastRelay);
  assert.equal(await page.evaluate(() => lastRelay.codec), "h265");
  await page.goto("http://localhost/?auto-av1-network");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => typeof receiveStats === "function");
  assert.equal(await page.evaluate(() => lastRelay.codec), "h265");
  const codecs = await page.evaluate(() => {
    const sample = (codec, rttMs, decodeBacklog = false) => {
      receiveStats({codec, rttMs, rttFresh:true, decodeBacklog, fps:115, videoKbps:10000});
      return controlPackets.findLast(p => p.type === "stream.prefs").codec;
    };
    return [10, 120, 125, 110].map(ms => sample("H.265", ms))
      .concat([10, 10, 10].map(ms => sample("AV1", ms, true)));
  });
  assert.deepEqual(codecs, ["h265","h265","h265","av1","av1","av1","h265"]);
  console.log("Verified 120 FPS automatic AV1, 144 FPS capability rejection, congestion and overload recovery.");
  await page.goto("http://localhost/?unknown");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => events.includes("relay.request"));
  await page.evaluate(() => identifyHost());
  await page.waitForFunction(() => events.includes("rtc.offer"));
  assert.match(await page.evaluate(() => lastOffer.sdp), /H265\/90000/);
  await page.goto("http://localhost/?blackout");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => typeof receiveControl === "function");
  await page.evaluate(() => {
    receiveControl({type:"privacy.state", enabled:true, complete:true});
    receiveControl({type:"displays.list", active_id:1, displays:[{id:1, name:"Primary", is_main:true}]});
  });
  await page.getByRole("button", {name:"Expand tools and quality settings"}).click();
  const restore = page.getByRole("button", {name:"Restore screen"});
  await restore.waitFor();
  await page.waitForFunction(() => controlPackets.some(p => p.type === "stream.standby" && p.standby));
  assert.equal(await restore.getAttribute("aria-pressed"), "true");
  assert.ok(await page.evaluate(() => !controlPackets.some(p => p.type === "privacy.toggle")));
  await page.goto("http://localhost/?overlay");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.getByRole("button", {name:"Expand tools and quality settings"}).click();
  await page.getByRole("radio", {name:"Remote",exact:true}).click();
  assert.equal(await page.evaluate(() => controlPackets.at(-1).cursor_overlay), true);
  const pointer = page.locator("[data-remote-cursor]");
  const cursorMessage = packet => page.evaluate(p => receiveControl(p), packet);
  await cursorMessage({type:"stream.state", pipeline:"Wayland", cursor_overlay:true});
  await cursorMessage({type:"cursor.position", visible:true, x:0.25, y:0.5});
  await pointer.waitFor({state:"attached"});
  await page.waitForFunction(() => document.querySelector("[data-remote-cursor]")?.style.transform.includes("translate3d"));
  assert.equal(await pointer.evaluate(el => el.hidden), false);
  const beforeMove = await pointer.evaluate(el => el.style.transform);
  await cursorMessage({type:"cursor.position", visible:true, x:0.75, y:0.5});
  assert.notEqual(await pointer.evaluate(el => el.style.transform), beforeMove);
  await cursorMessage({type:"cursor.image",hash:"spot",hot_x:1,hot_y:2,png:await page.evaluate(() => {
    const c = document.createElement("canvas"); c.width = c.height = 12;
    return c.toDataURL().split(",")[1];
  })});
  await pointer.locator("img").waitFor({state:"attached"});
  assert.equal(await pointer.locator("img").evaluate(el => el.style.transform),"translate(-1px, -2px)");
  await cursorMessage({type:"cursor.position", visible:true, x:7, y:0.5});
  assert.equal(await pointer.evaluate(el => el.hidden), true);
  await cursorMessage({type:"cursor.position", visible:true, x:1, y:1});
  await cursorMessage({type:"cursor.position", visible:false});
  assert.equal(await pointer.evaluate(el => el.hidden), true);
  await cursorMessage({type:"stream.state", pipeline:"Wayland", cursor_overlay:false});
  await pointer.waitFor({state:"detached"});
  console.log("Remote cursor position, visibility, hot spot and negotiated overlay passed.");
  await page.goto("http://localhost/?chroma");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.getByRole("button", { name: "Expand viewing settings" }).click();
  const firstCursor = page.getByRole("radiogroup", { name: "Cursor", exact: true });
  const remote = firstCursor.getByRole("radio", {name: "Remote", exact: true});
  await remote.click();
  await page.evaluate(() => receiveControl({type:"stream.state", remote_cursor_unavailable:true}));
  assert.equal(await remote.getAttribute("aria-checked"), "true");
  await page.evaluate(() => receiveControl({type:"stream.state", pipeline:"MFT", remote_cursor_unavailable:true}));
  await firstCursor.getByRole("radio", {name:"Local", checked:true}).waitFor();
  await page.getByText(/Remote cursor unavailable/).waitFor();
  const chroma = page.getByRole("button", { name: "4:4:4 text", exact: true });
  await chroma.click();
  assert.equal(await page.evaluate(() => controlPackets.findLast(p => p.type === "stream.prefs").chroma_444), true);
  const state = (wanted, actual, pipeline = "encoder") => page.evaluate(
    packet => receiveControl(packet),
    { type: "stream.state", pipeline, requested_chroma_444: wanted, chroma_444: actual },
  );
  await state(false, false);     // A report from the old encoder.
  await state(true, false, ""); // Capture has not restarted yet.
  await state(true, undefined); // Missing actual state cannot confirm the request.
  assert.ok(await chroma.isDisabled());
  assert.equal(await chroma.getAttribute("aria-pressed"), "false");
  assert.equal(await page.evaluate(() => window.savedChroma ?? null), null);
  await state(true, true);
  await chroma.and(page.locator('[aria-pressed="true"][aria-busy="false"]')).waitFor();
  assert.equal(await page.evaluate(() => savedChroma), "444");
  await state(true, false); // A restarted encoder can lose 4:4:4 support.
  await page.getByText(/4:4:4 is unavailable/).waitFor();
  await state(true, true);
  assert.equal(await chroma.getAttribute("aria-pressed"), "false");
  await chroma.click();
  await state(true, true);
  await chroma.click();
  assert.equal(await page.evaluate(() => controlPackets.findLast(p => p.type === "stream.prefs").chroma_444), false);
  assert.equal(await chroma.getAttribute("aria-pressed"), "true");
  await state(false, false);
  await chroma.and(page.locator('[aria-pressed="false"][aria-busy="false"]')).waitFor();
  assert.equal(await page.evaluate(() => savedChroma), "420");
  await chroma.click();
  await state(true, true);
  const recovery = await page.evaluate(() => {
    const before = controlPackets.length;
    chromaDecodeFailed();
    chromaDecodeFailed();
    return controlPackets.slice(before);
  });
  assert.deepEqual(recovery.map(p => p.chroma_444), [false], "decode failure switches the host to 4:2:0 once");
  await state(true, true);
  assert.ok(await chroma.isDisabled());
  await state(false, false);
  await page.getByText(/4:4:4 playback failed/).waitFor();
  assert.equal(await page.evaluate(() => savedChroma), "420");
  console.log("Verified mobile direct offers and 4:4:4 confirmation, stale state and downgrade.");
  await page.goto("http://localhost/?relay-stall");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => events.includes("relay.request"));
  await page.evaluate(() => relayStall());
  await page.waitForFunction(() => events.includes("rtc.offer"));
  assert.equal(await page.evaluate(() => events.filter(e => e === "relay.request").length), 1);
  await page.goto("http://localhost/?stall");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => typeof window.showFirstFrame === "function");
  await page.evaluate(() => document.querySelector("video").dispatchEvent(new Event("loadeddata")));
  assert.equal(await page.locator("[data-mode]").first().getAttribute("data-state"), "connecting");
  await page.evaluate(() => window.showFirstFrame(performance.now()));
  await page.locator('[data-mode="p2p"][data-state="connected"]').waitFor();
  await page.evaluate(() => setMonitorTarget("committed"));
  await page.locator('[data-monitor-target="committed"]').waitFor();
  await page.evaluate(() => stall(false));
  await page.waitForFunction(() => controlPackets.some(packet => packet.type === "capture.restart"));
  assert.equal(await page.evaluate(() => window.lastMonitorTarget), "committed");
  assert.ok(await page.evaluate(() => !events.includes("chroma.failed")), "No incoming packets cannot prove decoder failure");
  await page.evaluate(() => stall(true));
  await page.waitForFunction(() => events.includes("chroma.failed"));
  assert.equal(await page.evaluate(() => controlPackets.filter(packet => packet.type === "capture.restart").length), 1);
  for (const kind of ["missing", "invalid", "premature"]) {
    await page.goto("http://localhost/?" + kind);
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    await page.locator('[data-state="error"]').waitFor();
    assert.deepEqual(await page.evaluate(() => events), [], "no offer or relay before a compatible greeting");
  }
  for (const kind of ["turn", "direct", "fallback", "busy"]) {
    await page.goto("http://localhost/?" + kind);
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    await page.locator('[data-mode="ws-relay"][data-state="connected"]').waitFor();
    assert.deepEqual(await page.evaluate(() => events), ["relay.request"]);
    if (kind === "busy") {
      // While an input is held, even the candidate video must stay off.
      await page.waitForTimeout(1800);
      assert.ok(await page.evaluate(() => !events.includes("rtc.offer")));
      assert.ok(await page.locator('[data-mode="ws-relay"][data-state="connected"]').isVisible());
      await page.evaluate(() => { window.canUpgrade = true; });
    }
    await page.waitForFunction(() => events.includes("probe-checked"));
    if (kind !== "turn") {
      await page.locator('[data-mode="p2p"][data-state="connected"]').waitFor();
      assert.ok(await page.evaluate(() => controlPackets.some(packet => packet.type === "stream.standby" && packet.standby)));
      assert.ok(await page.evaluate(() => !events.includes("relay-closed")));
      if (kind === "fallback") {
        const stops = await page.evaluate(() => window.micStops);
        await page.evaluate(() => failDirect());
        await page.locator('[data-mode="ws-relay"][data-state="connected"]').waitFor();
        assert.equal(await page.evaluate(() => window.micStops), stops + 1);
        assert.ok(await page.evaluate(() => controlPackets.some(packet => packet.type === "stream.standby" && packet.standby === false)));
        assert.ok(await page.evaluate(() => !events.includes("relay-closed")));
      } else {
        await page.waitForFunction(() => events.includes("relay-closed"));
        assert.ok(await page.evaluate(() => directSession && lastHangup.successor_session_id === directSession));
        await page.evaluate(() => { window.holdRelayFrame = true; failDirect(); });
        await page.locator('[data-mode="ws-relay"][data-state="connecting"]').waitFor();
        await page.waitForFunction(() => window.presentRelay);
        await page.evaluate(() => presentRelay());
        await page.locator('[data-mode="ws-relay"][data-state="connected"]').waitFor();
      }
    } else {
      await page.waitForFunction(() => events.includes("rtc.hangup"));
      assert.ok(await page.locator('[data-mode="ws-relay"][data-state="connected"]').isVisible());
      assert.ok(await page.evaluate(() => !events.includes("relay-closed")));
    }
  }
  await page.goto("http://localhost/?av1-retry");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.locator('[data-mode="p2p"][data-state="connected"]').waitFor();
  assert.deepEqual(await page.evaluate(() => offers), ["av1", "h265"]);
  assert.ok(await page.evaluate(() => !events.includes("relay-closed")));
  console.log("Re-offered H.265 once after AV1 encoder failure, keeping the original relay active.");
  await page.goto("http://localhost/?view");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => controlPackets.some(packet => packet.type === "stream.prefs"));
  assert.deepEqual(await page.evaluate(() => controlPackets.filter(packet => packet.type === "stream.prefs").map(p => p.remote_cursor)), [false]);
  const prefs = await page.evaluate(() => controlPackets.find(packet => packet.type === "stream.prefs"));
  assert.equal(prefs.video_limit_kbps, 1500);
  const startup = await page.evaluate(() => lastRelay);
  assert.equal(startup.type, "stream.prefs");
  assert.equal(startup.bitrate_kbps, 1500);
  assert.equal(startup.fps_cap, prefs.fps_cap);
  assert.equal(startup.remote_cursor, false);
  assert.equal(startup.clipboard_mode, undefined);
  assert.ok(prefs.bitrate_kbps > 0 && prefs.bitrate_kbps <= 1500);
  assert.equal(prefs.fps_cap, 30);
  assert.equal(prefs.clipboard_mode, "off");
  const stage = page.locator("#root > div").first();
  assert.equal(await stage.evaluate(el => getComputedStyle(el).cursor), "default");
  await stage.dispatchEvent("mousedown", { button: 0 });
  await stage.dispatchEvent("mouseup", { button: 0 });
  await stage.dispatchEvent("wheel", { deltaY: 30 });
  await page.keyboard.press("KeyA");
  assert.ok(await page.evaluate(() => controlPackets.every(packet => ["stream.prefs", "stream.visibility"].includes(packet.type) ||
    (packet.type === "clipboard.prefs" && packet.clipboard_mode === "off"))));
  const button = name => page.getByRole("button", { name, exact: true });
  const audio = button("Audio");
  await page.evaluate(() => {
    const sample = { fps: 30, audioKbps: 40, videoKbps: 1500, codec: "H.264" };
    receiveStats({ ...sample, rttMs: 88, rttFresh: false });
    receiveStats({ ...sample, rttMs: 220, rttFresh: true });
  });
  await page.waitForFunction(() => latencies.length > 0);
  assert.deepEqual(await page.evaluate(() => latencies), [220], "only a fresh RTT can update the device list");
  await page.locator('[data-tip="Mute remote audio"]').waitFor();
  assert.equal(await audio.getAttribute("aria-pressed"), "true");
  // Loading account preferences mounts a first-use hint inside the Profiler.
  // Let that independent render settle before measuring telemetry updates.
  await page.locator("[data-stream-hint]").waitFor();
  const hiddenRenders = await page.evaluate(async () => {
    const paint = () => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
    await paint();
    const before = streamRenders;
    if (before === 0) throw new Error("StreamPage render counter inactive");
    for (const fps of [119, 120, 118]) {
      await receiveControl({type:"stream.metrics", capture_fps:fps, send_fps:fps, video_send_kbps:12000, audio_failed:false});
      receiveStats({fps, rttMs:12, audioKbps:40, videoKbps:12000, codec:"H.264"});
      await paint();
    }
    return streamRenders - before;
  });
  assert.equal(hiddenRenders, 0, "hidden sampling should not re-render StreamPage");
  await page.evaluate(() => receiveControl({type:"stream.metrics", audio_failed:true}));
  await page.locator('[data-tip="Remote audio unavailable"]').waitFor();
  await page.evaluate(() => receiveControl({type:"stream.metrics", audio_failed:false}));
  await page.locator('[data-tip="Mute remote audio"]').waitFor();
  await page.evaluate(() => receiveControl({type:"stream.metrics", capture_fps:117, encode_fps:107, send_fps:106, audio_failed:false}));
  await page.keyboard.press("Control+Shift+I");
  await page.locator("footer button").click();
  await button("Show debug details").click();
  for (const [label, fps] of [["Captured", "117"], ["Encoded", "107"], ["Sent", "106"]]) {
    await page.locator("footer dl div").filter({ hasText: label }).getByText(fps, { exact: true }).waitFor();
  }
  await page.keyboard.press("Control+Shift+I");
  await page.locator("footer").waitFor({ state: "hidden" });
  assert.equal(await audio.getAttribute("data-tip"), "Mute remote audio");
  await page.evaluate(() => receiveStats({ fps: 30, rttMs: 5, audioKbps: 0, videoKbps: 1500, codec: "H.264" }));
  await page.locator('[data-tip="Enabled, waiting for remote audio"]').waitFor();
  assert.equal(await button("Send key combos").count(), 0);
  await button("Expand viewing settings").click();
  assert.ok(await button("Screenshot").isEnabled());
  assert.ok(await button("Refresh video").isEnabled());
  assert.equal(await button("Clipboard").count(), 0);
  const cursor = page.getByRole("radiogroup", { name: "Cursor", exact: true });
  await cursor.getByRole("radio", { name: "Remote", exact: true }).click();
  assert.equal(await page.evaluate(() => controlPackets.at(-1).remote_cursor), true);
  assert.equal(await page.evaluate(() => controlPackets.at(-1).cursor_overlay), false);
  await page.evaluate(() => receiveControl({type:"stream.state", pipeline:"Wayland", cursor_overlay:true}));
  assert.equal(await page.locator("[data-remote-cursor]").count(),0);
  assert.equal(await stage.evaluate(el => getComputedStyle(el).cursor), "none");
  await cursor.getByRole("radio", { name: "Local", exact: true }).click();
  assert.equal(await page.evaluate(() => controlPackets.at(-1).remote_cursor), false);
  assert.equal(await stage.evaluate(el => getComputedStyle(el).cursor), "default");
  await page.getByRole("button", { name: /View only · Resume control/ }).click();
  await button("Send key combos").waitFor();
  await page.waitForFunction(() => controlPackets.some(packet => packet.type === "clipboard.prefs" && packet.clipboard_mode === "text_image"));
  await button("Send key combos").click();
  const secureAttention = page.getByRole("menuitem", { name:/Ctrl\+Alt\+Del/ });
  assert.equal(await secureAttention.count(), 0);
  await page.evaluate(() => receiveControl({type:"stream.state",can_send_cad:true}));
  await secureAttention.click();
  assert.ok(await page.evaluate(() => controlPackets.some(packet => packet.combo === "Ctrl+Alt+Del")));
  const moves = await stage.evaluate(el => {
    const dispatch = (type, x) => el.dispatchEvent(new MouseEvent(type, { bubbles:true, clientX:x, clientY:200 }));
    const count = () => controlPackets.filter(p => p.code === 0x11).length;
    const before = count();
    dispatch("mousemove", 100);
    const first = count();
    dispatch("mousemove", 110);
    dispatch("mousedown", 120);
    el.querySelector("[data-stream-toolbar] button").dispatchEvent(
      new MouseEvent("mouseup", { bubbles:true, clientX:120, clientY:200 }));
    return { before, first, afterClick:count(), buttons:controlPackets.filter(p => p.type === "mb").slice(-2) };
  });
  assert.deepEqual(moves.buttons.map(p => p.dn), [true, false], "release must survive crossing into HUD");
  assert.ok(moves.buttons[0].pointer_seq && moves.buttons[1].pointer_seq === moves.buttons[0].pointer_seq + 1);
  assert.equal(moves.first, moves.before + 1, "first absolute move must be synchronous");
  await page.waitForTimeout(40);
  assert.equal(await page.evaluate(() => controlPackets.filter(p => p.code === 0x11).length), moves.afterClick,
    "old coordinates must not be sent after a click");
  await stage.evaluate(el => {
    const dataTransfer = new DataTransfer();
    dataTransfer.items.add(new File([new Uint8Array(1000000)], "in-progress.txt"));
    dataTransfer.items.add(new File(["queued"], "queued.txt"));
    el.dispatchEvent(new DragEvent("drop", { bubbles: true, dataTransfer }));
  });
  await page.waitForFunction(() => controlPackets.some(p => p.type === "file.probe"));
  await button("View only").click();
  await page.waitForFunction(() => controlPackets.filter(p => p.type === "clipboard.prefs").at(-1)?.clipboard_mode === "off");
  await button("Send key combos").waitFor({ state: "hidden" });
  assert.equal(await stage.evaluate(el => getComputedStyle(el).cursor), "default");
  assert.equal(await page.evaluate(() => controlPackets.filter(p => p.remote_cursor !== undefined).length), 3);
  assert.ok(await page.evaluate(() => controlPackets.some(p => p.type === "file.cancel" &&
    p.id === controlPackets.find(packet => packet.type === "file.probe").id)));
  assert.equal(await page.getByText("queued.txt").count(), 0);
  await page.evaluate(() => receiveControl({
    type: "displays.list", active_id: 1,
    displays: [{ id: 1, name: "Primary", is_main: true }, {
      id: 2, name: "Second display", managed: true, removable: true, is_virtual: true,
      modes: [{ width: 1920, height: 1080, refresh_rate: 60 }],
    }],
  }));
  await page.getByRole("tab", { name: /Second display/ }).click({ button: "right" });
  await page.getByRole("menuitem", { name: "Stop viewing this display" }).waitFor();
  assert.equal(await page.getByRole("menuitem", { name: /Remove display|1920/ }).count(), 0);
  await page.keyboard.press("Escape");
  await button("Select a display or open in a new window").click();
  const [detached] = await Promise.all([
    page.waitForEvent("popup"),
    page.getByRole("menuitem", { name: /Open this display in a new window/ }).nth(1).click(),
  ]);
  await detached.waitForURL(url => url.searchParams.get("stream") === "fixture");
  const detachedParams = new URL(detached.url()).searchParams;
  assert.equal(detachedParams.get("display"), "2");
  assert.equal(detachedParams.get("secondary"), "1");
  assert.equal(detachedParams.get("view"), "1");
  await detached.close();
  await page.getByRole("button", { name: /View only · Resume control/ }).click();
  await page.getByText("queued.txt").waitFor();
  assert.equal(await page.getByText("Cancelled", { exact: true }).count(), 2);
  assert.equal(await page.evaluate(() => controlPackets.some(p => p.type === "file.start")), false);
  await button("Power").click();
  await page.getByRole("menuitem", { name: /Restart/ }).click();
  await button("Restart now").waitFor();
  await page.evaluate(() => receiveControl({type:"host.status", status:"error", error:"fixture"}));
  await button("Retry connection").waitFor();
  assert.equal(await button("Restart now").count(), 0);
  for (const name of ["Power", "Send key combos", "Clipboard", "Type text", "Send files"]) {
    assert.ok(await button(name).isDisabled(), name);
  }
  await button("Retry connection").click();
  await page.waitForFunction(() => controlPackets.filter(p => p.type === "clipboard.prefs").at(-1)?.clipboard_mode === "text_image");
  assert.equal(await page.getByRole("dialog").count(), 0);
  assert.equal(await page.evaluate(() => controlPackets.some(p => p.type === "system.power")), false);
  console.log("Verified view-only input blocking, visible local pointer, optional remote pointer and viewing tools");
  await page.goto("http://localhost/?restricted");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => controlPackets.some(packet => packet.type === "clipboard.prefs" && packet.clipboard_mode === "text_image"));
  await button("Expand tools and quality settings").click();
  await button("Remote terminal").waitFor();
  assert.equal(await button("Send files").count(), 0);
  assert.equal(await button("File manager").count(), 0);
  await stage.evaluate(el => {
    const dataTransfer = new DataTransfer();
    dataTransfer.items.add(new File(["fixture"], "disallowed.txt"));
    el.dispatchEvent(new DragEvent("dragover", { bubbles: true, dataTransfer }));
  });
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  assert.equal(await page.getByText("Drop to send files to the remote device").count(), 0);
  await stage.evaluate(el => {
    const dataTransfer = new DataTransfer();
    dataTransfer.items.add(new File(["fixture"], "disallowed.txt"));
    el.dispatchEvent(new DragEvent("drop", { bubbles: true, dataTransfer }));
  });
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  assert.equal(await page.getByText("disallowed.txt").count(), 0);
  assert.equal(await page.evaluate(() => controlPackets.some(p => p.type === "file.probe")), false);
  console.log("Disabled host file access hides the upload action and rejects dropped files.");
  await page.goto("http://localhost/?mobile");
  await page.evaluate(() => localStorage.removeItem("xdesk-stream-hint-seen"));
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => controlPackets.some(packet => packet.type === "audio.prefs"));
  const hint = page.getByText(/to toggle the toolbar/);
  assert.doesNotMatch(await hint.innerText(), /view-only mode/);
  await page.evaluate(() => receiveControl({type:"stream.state", os:"android", fps_cap:30, bitrate_kbps:3000}));
  await button("Expand viewing settings").click();
  await page.getByText("30 FPS · 3 Mbps").waitFor();
  assert.equal(await button("4:4:4 text").count(), 0);
  assert.equal(await page.getByRole("radiogroup", { name: /Quality preset|Frame rate limit|Cursor/ }).count(), 0);
  assert.ok(await page.evaluate(() => controlPackets.every(p => !["stream.prefs","clipboard.prefs","abr.telemetry"].includes(p.type))));
  console.log("Mobile screen shares show the sender profile and skip unsupported controls");
  console.log("Verified relay first, direct upgrade on decoded video and preserving relay when the candidate requires TURN");
} finally {
  await browser.close();
}
