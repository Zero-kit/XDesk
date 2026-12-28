// Exercise the production worker and real WebCodecs with a local 64x32 red
// frame. No desktop capture, camera, microphone, or external service.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { readdirSync } from "node:fs";
import { build } from "esbuild";

const assets = "../server/internal/webui/dist/assets/";
const worker = readdirSync(assets).find(name => /^wsRelayWorker-.*\.js$/.test(name));
assert.ok(worker, "Run npm run build before testing the video worker");
const { chromium } = createRequire(import.meta.url)("playwright");
const fixture = await build({
  bundle: true, write: false, format: "esm",
  define: { "process.env.NODE_ENV": '"production"', "import.meta.env": "{}" },
  stdin: { resolveDir: process.cwd(), contents: `
    import { WSRelayPlayer } from "./src/lib/wsRelayPlayer";
    window.newPlayer = function(fixedProfile = false, allowSoftwareAV1 = false) {
      const player = new WSRelayPlayer({
        canvas: document.querySelector("canvas"), audioEnabled: false, sessionId: "test",
        replaceCanvas() {
          const fresh = document.createElement("canvas");
          document.querySelector("canvas").replaceWith(fresh);
          replacements++;
          return fresh;
        },
        fixedProfile, allowSoftwareAV1, onRelayCodecFailure() { window.fallbacks++; },
        onChromaFailure() { window.chromaFallbacks++; },
        onFrame() { painted++; },
        onFirstFrame() { first++; },
        onError(message) { errors.push(message); },
      });
      return player;
    };
  ` },
});

const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage();
  await page.route("**/*", route => {
    const url = new URL(route.request().url());
    if (url.origin !== "http://localhost") return route.abort();
    if (url.pathname === "/fixture.js") return route.fulfill({ contentType: "text/javascript", body: fixture.outputFiles[0].text });
    if (url.pathname === "/wsRelayWorker.ts") return route.fulfill({ path: assets + worker, contentType: "text/javascript" });
    if (url.pathname === "/api/auth/ws-ticket") return route.fulfill({ json: { ticket: "local" } });
    return route.fulfill({ contentType: "text/html", body: "<canvas></canvas>" });
  });
  await page.goto("http://localhost/");
  await page.evaluate(() => {
    Object.assign(window, { painted: 0, first: 0, errors: [], replacements: 0 });
    window.WebSocket = class {
      static OPEN = 1;
      readyState = 1;
      constructor() { window.socket = this; queueMicrotask(() => this.onopen()); }
      keyRequests = 0;
      send(packet) {
        if (packet[0] === 3 && JSON.parse(new TextDecoder().decode(packet.subarray(1))).type === "keyframe.req") {
          this.keyRequests++;
        }
      }
      close() { this.readyState = 3; }
    };
  });
  await page.addScriptTag({ type: "module", url: "http://localhost/fixture.js" });
  await page.waitForFunction(() => !!window.newPlayer);
  // Generated with FFmpeg's color source, libx264 baseline, no encoder SEI.
  const key = "AAAAAWdCwArZBFsBEAAAAwAQAAADA8DxImSAAAAAAWjLg8sgAAABZYiECfEYoAAjWxwABDRjgACVRJycnXXXXg==";
  // A 64x32 SDR green frame from FFmpeg libaom-av1 in low-overhead OBU format.
  const av1Key = "EgAKCgAAAAKn/za+QBAyFBAAkAAAAgAAAADyTU/DuE0R5L/g";
  const sendFrame = (av1 = false) => page.evaluate(({ encoded, flags }) => {
    const bytes = Uint8Array.from(atob(encoded), char => char.charCodeAt(0));
    const frame = new Uint8Array(6 + bytes.length);
    frame.set([1, flags], 0);
    frame.set(bytes, 6);
    socket.onmessage({ data: frame.buffer });
    return frame.byteLength === 0;
  }, { encoded: av1 ? av1Key : key, flags: av1 ? 5 : 1 });
  const checkPixels = (av1 = false) => page.waitForFunction(green => {
    const sample = document.createElement("canvas").getContext("2d");
    sample.drawImage(document.querySelector("canvas"), 0, 0);
    const [r, g, b] = sample.getImageData(16, 16, 1, 1).data;
    return green ? g > 95 && r < 40 && b < 40 : r > 200 && g < 50 && b < 50;
  }, av1, { timeout: 4000 });
  const hasAV1 = await page.evaluate(async () => (await VideoDecoder.isConfigSupported({
    codec: "av01.0.08M.08", hardwareAcceleration: "no-preference", optimizeForLatency: true,
  })).supported);
  for (let iteration = 1; iteration <= 3; iteration++) {
    const av1 = iteration === 2 && hasAV1;
    await page.evaluate(({disableWorker, av1}) => {
      window.player?.close();
      if (disableWorker) window.Worker = undefined;
      window.socket = null;
      // This fixture deliberately selects AV1 even on CPU-only CI.
      window.player = newPlayer(false, av1);
    }, {disableWorker: iteration === 3, av1});
    await page.waitForFunction(() => window.socket || errors.length, null, { timeout: 3000 });
    const detached = await sendFrame(av1);
    assert.equal(detached, iteration !== 3);
    await page.waitForFunction(n => first === n || errors.length, iteration, { timeout: 5000 });
    assert.deepEqual(await page.evaluate(() => errors), []);
    await checkPixels(av1);
    if (av1) console.log("Verified AV1 Worker decode and green pixels on the reconnected canvas.");
    assert.deepEqual(await page.evaluate(() => [painted, replacements]), [iteration, iteration - 1]);
  }
  const lostContext = await page.evaluate(() => {
    const gl = document.querySelector("canvas").getContext("webgl2");
    const extension = gl?.getExtension("WEBGL_lose_context");
    if (!extension) return false;
    extension.loseContext();
    return true;
  });
  if (lostContext) {
    await page.waitForFunction(() => replacements === 3 && socket.keyRequests === 1, null, { timeout: 3000 });
    await sendFrame();
    await checkPixels();
    assert.deepEqual(await page.evaluate(() => [first, painted, errors]), [3, 4, []]);
  }
  await page.evaluate(() => {
    window.chromaFallbacks = 0;
    player.onVideoEvent("chroma.failed");
  });
  assert.equal(await page.evaluate(() => chromaFallbacks), 1);
  for (const fixed of [false, true]) {
    await page.evaluate(fixed => {
      player.close();
      window.socket = null;
      window.fallbacks = 0;
      window.player = newPlayer(fixed);
    }, fixed);
    await page.waitForFunction(() => !!window.socket, null, { timeout: 3000 });
    await page.evaluate(() => {
      player.onVideoEvent("codec.failed");
      player.onVideoEvent("codec.failed");
    });
    assert.deepEqual(await page.evaluate(() => [fallbacks, errors.length, socket.readyState]),
      fixed ? [0, 1, 3] : [1, 0, 1]);
    if (fixed) assert.match(await page.evaluate(() => errors.pop()), /H\.264/);
  }
  // Simulate GPU failures independently of the test system's GPU. Keep the
  // actual H.264 decoder and verify pixels drawn to the new 2D canvas.
  for (const failure of ["texture", "event", "lost", "upload", "terminal"]) {
    await page.evaluate(mode => {
      player.close();
      const original = document.createElement("canvas");
      document.querySelector("canvas").replaceWith(original);
      Object.assign(window, { first: 0, painted: 0, replacements: 0, socket: null, original });
      const gl = new Proxy({
        createTexture: () => mode === "texture" ? null : {},
        isContextLost: () => mode === "lost" && original.width === 64,
        NO_ERROR: 0, getError: () => mode === "upload" ? 1282 : 0,
      }, { get(target, prop) { return target[prop] ?? (() => true); } });
      original.getContext = type => type === "webgl2" ? gl : null;
      window.player = newPlayer();
    }, failure);
    await page.waitForFunction(() => !!window.socket, null, { timeout: 3000 });
    if (failure === "event" || failure === "terminal") {
      await page.evaluate(terminal => {
        if (terminal) HTMLCanvasElement.prototype.getContext = () => null;
        original.dispatchEvent(new Event("webglcontextlost"));
        original.dispatchEvent(new Event("webglcontextlost"));
      }, failure === "terminal");
    } else if (failure !== "texture") {
      await sendFrame();
    }
    await page.waitForFunction(() => replacements === 1, null, { timeout: 3000 });
    assert.equal(await page.evaluate(() => painted), 0, failure + " must not count a failed draw");
    if (failure === "terminal") {
      await page.waitForFunction(() => errors.length === 1 && socket.readyState === 3, null, { timeout: 1000 });
      break;
    }
    assert.equal(await page.evaluate(() => !!document.querySelector("canvas").getContext("2d")), true);
    if (failure !== "texture") assert.equal(await page.evaluate(() => socket.keyRequests), 1);
    await sendFrame();
    await checkPixels();
    assert.deepEqual(await page.evaluate(() => [first, painted, replacements, errors]), [1, 1, 1, []]);
  }
  await page.evaluate(() => player.close());
  console.log("Verified H.264 worker pixels, reconnects, WebGL recovery and terminal render cleanup.");
} finally {
  await browser.close();
}
