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
      plugin.onResolve({ filter: /^\.\.\/lib\/wsRelayPlayer$/ }, ({ path }) => ({
        path, namespace: "transport-fixture",
      }));
      plugin.onLoad({ filter: /.*/, namespace: "transport-fixture" }, () => ({
        contents: `
          export class WSRelayPlayer {
            constructor(options) {
              window.receiveControl = packet => options.onControlMessage(JSON.stringify(packet));
              window.chromaDecodeFailed = () => options.onChromaFailure();
              queueMicrotask(() => { options.onOpen(); options.onFrame(); });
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
  stdin: {
    resolveDir: process.cwd(), loader: "jsx", contents: `
      import { createRoot } from "react-dom/client";
      import { useRef, useState } from "react";
      import { useStreamConnection } from "./src/hooks/useStreamConnection";
      import { StreamPage } from "./src/pages/StreamPage";
      import { DEFAULT_PREFS } from "./src/lib/prefs";
      import { setLanguage } from "./src/i18n";
      import { VideoWatch } from "./src/lib/videoWatch";
      import { setStoredToken } from "./src/lib/api";
      setStoredToken("fixture");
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
        send(raw) {
          const msg = JSON.parse(raw);
          window.events.push(msg.type);
          if (msg.type === "rtc.offer") {
            offers.push(msg.payload.codec);
            window.lastOffer = msg.payload;
          }
        }
      };
      setLanguage("en-US");
      window.events = [];
      window.offers = [];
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
          const channel = { readyState: "open", send() {} };
          if (label === "ctrl-reliable") this.ctrl = channel;
          return channel;
        }
        async createOffer() {
          return {type:"offer", sdp:this.videoCaps.map((c,i) =>
            "a=rtpmap:"+(42+i)+" "+c.mimeType.split("/")[1]+"/90000").join("\\r\\n")};
        }
        async setLocalDescription() {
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
        iceServers: [], fixedProfile: false, chroma444Ref: ref(false), transportPrefRef: ref("auto"), codecPrefRef: ref(location.search === "?av1-retry" ? "av1" : "auto"),
        userCeilingQualityRef: ref("original"), requestedQualityRef: ref("original"),
        abrStateRef: ref(null), audioEnabledRef: ref(false), audioOn: false,
        transportModeRef: ref("p2p"), pcRef: ref(null), inputRtRef: ref(null),
        ctrlChRef: ref(null), socketRef: ref(null), wsRelayRef: ref(null),
        sessionIdRef: ref(""), watchRef: ref(new VideoWatch()), mediaBytesRef: ref(0),
        clipToastTimerRef: ref(null), relayCanUpgrade: ref(() => window.canUpgrade),
        retryRef: ref({cancel(){}, reset(){}}),
        setConnStage(){}, setConnError(){}, setAudioHint(){}, setAudioOn(){},
        setStats(){}, resetReportedState(){}, cancelPendingPaste(){}, sendCtrl(){ return true; },
        sendStreamPrefs(){ return true; }, handleControlMessage(){}, onChromaFailure(){return false;},
      };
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
        useStreamConnection({
          ...shared, stopMic: () => { window.micStops = (window.micStops || 0) + 1; }, deviceId:"fixture", transportMode, setTransportMode, setConnState,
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
      function LateMobile() {
        const [os, setOs] = useState("");
        window.identifyHost = () => setOs("Android 14");
        return <StreamPage mode="web" device={{id:"fixture", name:"Device", os}} initialViewOnly
          prefs={{...DEFAULT_PREFS, transportMode:"auto", codec:"h264"}} iceServers={[]} onDisconnect={() => {}} />;
      }
      const fixed = location.search.startsWith("?mobile");
      const rtc444 = location.search === "?rtc-444";
      createRoot(document.querySelector("#root")).render(location.search === "?unknown" ? <LateMobile /> : ["?view", "?mobile", "?mobile-auto", "?rtc-444", "?chroma", "?overlay"].includes(location.search) ? (
        <StreamPage mode="web" device={{id:"fixture", name:"Device", os: fixed ? "Android 14" : location.search === "?overlay" ? "linux" : "windows"}} initialViewOnly={location.search !== "?overlay"}
          prefs={{...DEFAULT_PREFS, fpsCap:30, videoLimitKbps:1500,
            transportMode:rtc444 ? "turn" : location.search === "?mobile-auto" ? "auto" : "ws-relay",
            chroma:rtc444 || fixed ? "444" : "420", codec:"h264"}} iceServers={[]} onDisconnect={() => {}}
          onDevicePrefsChange={change => { window.savedChroma = change.chroma; }} />
      ) : <Demo />);
    `,
  },
});

const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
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
    }
  }
  await page.goto("http://localhost/?unknown");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => events.includes("relay.request"));
  await page.evaluate(() => identifyHost());
  await page.waitForFunction(() => events.includes("rtc.offer"));
  assert.match(await page.evaluate(() => lastOffer.sdp), /H265\/90000/);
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
  await page.goto("http://localhost/?stall");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.locator('[data-mode="p2p"][data-state="connected"]').waitFor();
  await page.evaluate(() => stall(false));
  await page.waitForFunction(() => controlPackets.some(packet => packet.type === "capture.restart"));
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
  assert.deepEqual(await page.evaluate(() => offers), ["av1", "h264"]);
  assert.ok(await page.evaluate(() => !events.includes("relay-closed")));
  console.log("Re-offered H.264 once after AV1 encoder failure, keeping the original relay active.");
  await page.goto("http://localhost/?view");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => controlPackets.some(packet => packet.type === "stream.prefs"));
  assert.deepEqual(await page.evaluate(() => controlPackets.filter(packet => packet.type === "stream.prefs").map(p => p.remote_cursor)), [false]);
  const prefs = await page.evaluate(() => controlPackets.find(packet => packet.type === "stream.prefs"));
  assert.equal(prefs.video_limit_kbps, 1500);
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
  await button("View only").click();
  await page.waitForFunction(() => controlPackets.filter(p => p.type === "clipboard.prefs").at(-1)?.clipboard_mode === "off");
  await button("Send key combos").waitFor({ state: "hidden" });
  assert.equal(await stage.evaluate(el => getComputedStyle(el).cursor), "default");
  assert.equal(await page.evaluate(() => controlPackets.filter(p => p.remote_cursor !== undefined).length), 3);
  await page.evaluate(() => receiveControl({
    type: "displays.list", active_id: 1,
    displays: [{ id: 1, name: "Primary", is_main: true }, { id: 2, name: "Second display" }],
  }));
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
  console.log("Verified view-only input blocking, visible local pointer, optional remote pointer and viewing tools");
  await page.goto("http://localhost/?mobile");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => controlPackets.some(packet => packet.type === "audio.prefs"));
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
