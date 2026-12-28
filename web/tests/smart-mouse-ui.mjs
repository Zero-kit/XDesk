// Deterministic browser/desktop input fixture. No physical mouse or clipboard access.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { build } from "esbuild";

const { chromium } = createRequire(import.meta.url)("playwright");
const fixture = await build({
  bundle: true, write: false, jsx: "automatic",
  define: { "process.env.NODE_ENV": '"production"', "import.meta.env": "{}" },
  stdin: { resolveDir: process.cwd(), loader: "jsx", contents: `
    import { useEffect, useRef, useState } from "react";
    import { flushSync } from "react-dom";
    import { createRoot } from "react-dom/client";
    import { useTouchInput } from "./src/hooks/useTouchInput";
    import { StreamStageOverlay } from "./src/components/stream/StreamStageOverlay";
    import { useStreamInput } from "./src/hooks/useStreamInput";
    import { dispatchControlMessage } from "./src/lib/streamControl";
    import { DEFAULT_PREFS } from "./src/lib/prefs";

    const log = window.log = { lock: [], align: [], input: [], keys: [], keyboard: 0 };
    let owner;
    window.padReads = 0;
    window.pads = [];
    Object.defineProperty(navigator, "getGamepads", { value: () => {
      window.padReads++;
      if (window.denyPads) throw new DOMException("Blocked", "SecurityError");
      return window.pads;
    }});
    const changed = () => document.dispatchEvent(new Event("pointerlockchange"));
    Object.defineProperty(document, "pointerLockElement", {get: () => owner});
    document.exitPointerLock = () => { owner = null; changed(); };
    HTMLElement.prototype.requestPointerLock = async function(options) {
      log.lock.push(options?.unadjustedMovement ?? false);
      if (window.blockLock) throw new Error("User gesture required");
      if (options && window.rejectRaw) throw new Error("Unadjusted movement unavailable");
      owner = this;
      changed();
    };
    Object.defineProperty(navigator, "keyboard", { value: {
      lock: async () => { log.keyboard++; }, unlock: () => {},
    }});
    Object.defineProperty(navigator, "clipboard", { value: {
      readText: () => new Promise(resolve => { window.finishPaste = resolve; }),
    }});
    window.__TAURI_INTERNALS__ = { invoke: async (command, args) => {
      if (command === "align_stream_cursor") log.align.push(args);
    }};
    const noop = () => {};
    const sendCtrl = text => {
      if (text instanceof Uint8Array) {
        log.keys.push({ type: "binary", bytes: [...text] });
        return !window.dropMotion;
      }
      const packet = JSON.parse(text);
      if (window.dropRepeat && packet.type === "key" && packet.down) return false;
      log.keys.push(packet);
      return !(window.failWrite && packet.paste_id);
    };
    window.renders = 0;
    function Fixture() {
      window.renders++;
      const [viewOnly, setViewOnly] = useState(false);
      const [automatic, setAutomatic] = useState(true);
      const [connection, setConnection] = useState("connected");
      const [display, setDisplay] = useState(1);
      const [pointerLocked, setPointerLocked] = useState(false);
      const stageRef = useRef(null);
      const videoRef = useRef(null);
      const canvasRef = useRef(null);
      const refs = { smartMouseRef: useRef("auto"), remoteCursorLockedRef: useRef(false), viewOnlyRef: useRef(false) };
      refs.viewOnlyRef.current = viewOnly;
      const transport = useRef("ws-relay");
      const input = useStreamInput({
        ...refs, mode: window.testMode, stageRef, canvasRef, viewOnly, pointerLocked, setPointerLocked, activeDisplayId: display,
        prefs: { ...DEFAULT_PREFS, cmdCtrlSwap: "off" }, smartMouse: "auto", transportModeRef: transport, videoRef,
        fastPointer: () => !!window.direct, inputBuffered: () => window.bufferedBytes ?? 0,
        videoRotationRef: useRef(0), setNeedsLockGesture: noop, connState: connection, clipMode: automatic ? "auto_focus" : "manual_only",
        autoClip: automatic, watchRef: useRef({resume(){}}), pendingClipRef: useRef(""), lastSyncedClipRef: useRef(""), showToast: msg => { window.pasteNotice = msg; },
        sendCtrl,
        sendInputRt: data => { log.input.push([...data]); return true; },
      });
      const touch = useTouchInput({
        ...input, viewOnly, connState: connection, activeDisplayId: display, remoteCursorLocked: false,
        sendCtrl,
        sendInputRt: data => { log.input.push([...data]); return true; },
      });
      useEffect(() => {
        canvasRef.current.width = 1920;
        canvasRef.current.height = 1080;
      }, []);
      useEffect(() => {
        window.touch = touch;
        window.ack = (id, ok) => dispatchControlMessage(JSON.stringify({type:"clipboard.ack",paste_id:id,ok}),
          {...refs, onPasteAck:input.onPasteAck});
        window.idleInput = input.inputIsIdle;
        window.connection = connection;
        window.setConnection = next => flushSync(() => setConnection(next));
        window.setDisplay = next => flushSync(() => setDisplay(next));
        window.autoSync = automatic;
        window.setAutomatic = setAutomatic;
        window.state = (locked, x, y) => dispatchControlMessage(JSON.stringify({type:"cursor.state",locked,x,y}), {
          ...refs, setRemoteCursorLocked: noop, applyPointerLock: input.applyPointerLock,
        });
        window.move = (movementX, movementY) => input.handleMouseMove({ movementX, movementY, clientX: 300, clientY: 300 });
        window.wheel = init => input.handleWheel({ deltaMode: 0, deltaX: 0, deltaY: 100, ...init });
        window.rtc = on => { transport.current = on ? "p2p" : "ws-relay"; };
        window.hover = x => input.handleMouseMove({ clientX: x, clientY: 300 });
        window.button = down => input.handleMouseButton({ button: 0, clientX: 300, clientY: 300 }, down);
        window.observe = () => { touch.handleTouchCancel(); input.releaseLocalInputs(); setViewOnly(true); };
        window.observing = viewOnly;
      });
      return <div ref={stageRef} style={{width:800,height:600}}>
        <StreamStageOverlay canvasRef={canvasRef} videoRef={videoRef} connState="connected" videoRotation={0}
          transportMode="ws-relay" viewport={touch.viewport} stageCursor={touch.localCursor} />
      </div>;
    }
    createRoot(document.body.appendChild(document.createElement("div"))).render(<Fixture />);
  ` },
});
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  for (const mode of ["desktop", "web"]) {
    const page = await browser.newPage({ viewport: { width: 900, height: 700 } });
    page.setDefaultTimeout(4000);
    await page.evaluate(m => { window.testMode = m; window.rejectRaw = m === "web"; }, mode);
    await page.addStyleTag({ content: "canvas,video{width:800px;height:600px;position:absolute}" });
    await page.addScriptTag({ content: fixture.outputFiles[0].text });
    await page.waitForFunction(() => window.state !== undefined);
    const reads = () => page.evaluate(() => window.padReads);
    const idle = async () => {
      const before = await reads();
      await page.waitForTimeout(75);
      assert.equal(await reads(), before, "No gamepad wake-ups while idle");
    };
    await idle();
    await page.evaluate(() => {
      window.denyPads = true;
      window.dispatchEvent(new Event("gamepadconnected"));
      window.denyPads = false;
      window.pads = [{ connected: true, axes: [], buttons: [{ pressed: true }] }];
      window.dispatchEvent(new Event("gamepadconnected"));
    });
    await page.waitForFunction(() => window.padReads >= 6);
    await page.evaluate(() => {
      window.pads = [];
      window.dispatchEvent(new Event("gamepaddisconnected"));
    });
    await idle();
    assert.deepEqual(await page.evaluate(() => log.keys.map(k => k.type)), ["gamepad.reset"]);
    assert.equal(await page.evaluate(() => log.input.length), 2);
    await page.evaluate(() => {
      log.keys.length = log.input.length = 0;
      window.point = y => ({ touches: [{ clientX: 200, clientY: y }] });
      touch.handleTouchStart(point(300));
    });
    await page.waitForFunction(() => !!touch.localCursor.element.current);
    const renders = await page.evaluate(() => {
      window.position = () => new DOMMatrix(touch.localCursor.element.current.style.transform);
      for (let i = 0; i < 120; i++) touch.handleTouchMove(point(295 - i * 5));
      touch.handleTouchEnd({ touches: [] });
      return window.renders;
    });
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal(await page.evaluate(() => window.renders), renders, "120 touch samples must not rerender the stream");
    assert.equal(await page.evaluate(() => position().m42), 75, "Pointer must stop at the top of the visible frame");
    const edgePackets = await page.evaluate(() => log.input.length);
    assert.ok(edgePackets > 0 && edgePackets < 120, "omit stationary samples while clamped to the frame");
    assert.deepEqual(await page.evaluate(() => log.input.at(-1)), [0x11, 128, 0, 0, 0, 0, 0, 0, edgePackets]);
    console.log(mode, "120 touch samples sent", edgePackets, "packets");
    assert.deepEqual(await page.evaluate(() => log.keys), [], "First movement must not start a double-tap drag");
    const taps = await page.evaluate(() => {
      const second = { clientX: 320, clientY: 300 };
      touch.handleTouchStart(point(300));
      touch.handleTouchStart({ touches: [...point(300).touches, second] });
      touch.handleTouchEnd(point(300));
      touch.handleTouchMove(point(100));
      touch.handleTouchEnd({ touches: [] });
      const field = document.body.appendChild(document.createElement("input"));
      field.onkeyup = e => e.stopPropagation();
      window.dispatchEvent(new KeyboardEvent("keydown", { code: "KeyW" }));
      field.dispatchEvent(new KeyboardEvent("keyup", { bubbles: true, code: "KeyW" }));
      field.remove();
      return { keys: log.keys, samples: log.input.length };
    });
    assert.equal(taps.samples, edgePackets);
    assert.deepEqual(taps.keys.slice(0, 2).map(p => [p.btn, p.dn, p.pointer_seq]),
      [[2, true, edgePackets + 1], [2, false, edgePackets + 2]]);
    assert.deepEqual(taps.keys.slice(2), [{ type: "key", vk: 87, down: true }, { type: "key", vk: 87, down: false }]);
    await page.evaluate(() => { document.querySelector("canvas").height = 1440; });
    await page.waitForFunction(() => position().m42 === 0);
    await page.evaluate(() => { document.querySelector("canvas").height = 1080; });
    await page.waitForFunction(() => position().m42 === 75);
    for (const action of ["blur", "hide", "display", "disconnect"]) {
      const interrupted = await page.evaluate(action => {
        log.keys.length = 0;
        touch.handleTouchStart(point(300));
        if (action === "blur") dispatchEvent(new Event("blur"));
        if (action === "hide") {
          Object.defineProperty(document, "hidden", {value:true, configurable:true});
          document.dispatchEvent(new Event("visibilitychange"));
          delete document.hidden;
        }
        if (action === "display") setDisplay(2);
        if (action === "disconnect") {
          setConnection("error");
          setConnection("connected");
        }
        const idle = touch.touchInputIsIdle();
        touch.handleTouchEnd({ touches: [] });
        return { idle, buttons: log.keys.filter(p => p.type === "mb") };
      }, action);
      assert.deepEqual(interrupted, { idle: true, buttons: [] }, action + " ends the active touch");
    }
    const drag = await page.evaluate(() => {
      log.keys.length = 0;
      touch.handleTouchStart(point(300));
      touch.handleTouchEnd({ touches: [] });
      touch.handleTouchStart(point(300));
      touch.handleTouchMove(point(345));
      setDisplay(1);
      touch.handleTouchEnd({ touches: [] });
      return log.keys.map(p => [p.btn, p.dn, !!p.has_xy]);
    });
    assert.deepEqual(drag, [[0,true,true], [0,false,true], [0,true,true], [0,false,false]],
      "Switching displays releases the drag at its current position");
    const scroll = await page.evaluate(() => {
      const two = y => ({ touches: [...point(y).touches, {clientX:320, clientY:y}] });
      touch.handleTouchStart(two(300));
      touch.handleTouchMove(two(340));
      touch.handleTouchEnd({ touches: [] });
      const active = !touch.touchInputIsIdle();
      dispatchEvent(new Event("blur"));
      return { active, idle: touch.touchInputIsIdle() };
    });
    assert.deepEqual(scroll, { active: true, idle: true }, "Blur cancels inertial scrolling");
    const flick = await page.evaluate(() => {
      log.input.length = log.keys.length = 0;
      touch.handleTouchStart(point(300));
      touch.handleTouchEnd({ touches: [], changedTouches: point(345).touches });
      return [log.input.map(p => p[0]), log.keys.length];
    });
    assert.deepEqual(flick, [[0x11], 0], "Final touch displacement must not become a tap");
    const paced = await page.evaluate(() => {
      log.input.length = 0;
      let now = performance.now() + 100;
      performance.now = () => now;
      rtc(true);
      window.direct = false;
      hover(160);
      now += 4;
      hover(200);
      const relayed = log.input.length;
      window.direct = true;
      hover(250);
      const direct = log.input.length;
      now += 5;
      hover(260);
      delete performance.now;
      rtc(false);
      return [relayed, direct, idleInput()];
    });
    assert.deepEqual(paced, [1, 2, true], "High-refresh direct input consumes an overdue timer immediately");
    await page.waitForTimeout(140);
    const wheelOrder = await page.evaluate(() => {
      log.input.length = 0;
      const now = performance.now();
      performance.now = () => now;
      hover(160);
      hover(270);
      wheel();
      delete performance.now;
      return log.input.map(p => p[0]);
    });
    assert.deepEqual(wheelOrder, [0x11, 0x11, 0x12]);
    const ordered = await page.evaluate(() => {
      log.keys.length = log.input.length = 0;
      const now = performance.now();
      performance.now = () => now;
      rtc(true);
      hover(140);
      hover(270);
      wheel();
      wheel();
      dispatchEvent(new KeyboardEvent("keydown", { code: "ControlLeft", ctrlKey: true }));
      wheel({ ctrlKey: true });
      dispatchEvent(new KeyboardEvent("keyup", { code: "ControlLeft" }));
      button(true);
      button(false);
      rtc(false);
      wheel({ ctrlKey: true });
      delete performance.now;
      return { rt: log.input, ctrl: log.keys, idle: idleInput() };
    });
    assert.ok(ordered.idle);
    assert.deepEqual(ordered.rt.map(p => p[0]), [0x11, 0x12, 0x12],
      "Ordinary RTC input and WS scrolling stay on the real-time path");
    assert.deepEqual(ordered.ctrl.map(p => p.bytes?.[0] ?? p.type),
      [0x11, 0x12, "key", 0x12, "key", "mb", "mb"], "Pending positions and modifier scrolls use ordered RTC");
    const sequence = p => new DataView(Uint8Array.from(p).buffer).getUint32(5);
    const first = sequence(ordered.rt[0]);
    assert.equal(sequence(ordered.ctrl[0].bytes), first + 1);
    assert.equal(ordered.ctrl[5].pointer_seq, first + 2);
    assert.equal(ordered.ctrl[6].pointer_seq, first + 3);
    const pendingFallback = await page.evaluate(() => {
      log.keys.length = log.input.length = 0;
      rtc(true);
      window.bufferedBytes = 65536;
      hover(350);
      const pending = !idleInput();
      rtc(false);
      window.bufferedBytes = 0;
      return pending;
    });
    assert.ok(pendingFallback);
    await page.waitForFunction(() => idleInput());
    assert.deepEqual(await page.evaluate(() => [log.input, log.keys]), [[], []],
      "Warm fallback discards the delayed position even when connected throughout");
    const failedPosition = await page.evaluate(() => {
      rtc(true);
      window.bufferedBytes = 65536;
      hover(400);
      window.dropMotion = true;
      wheel();
      window.dropMotion = false;
      window.bufferedBytes = 0;
      rtc(false);
      return [log.input, log.keys.map(p => p.bytes[0]), idleInput()];
    });
    assert.deepEqual(failedPosition, [[], [0x11], true], "Failed positioning must not scroll a different window");
    await page.waitForTimeout(20);
    await page.evaluate(() => {
      log.input.length = 0;
      window.bufferedBytes = 65536;
      for (let i = 0; i < 500; i++) hover(100 + i);
      window.bufferedBytes = 0;
    });
    await page.waitForFunction(() => idleInput());
    const sentAfterDrain = await page.evaluate(() => log.input);
    assert.equal(sentAfterDrain.length, 1);
    assert.ok(sentAfterDrain[0][1] > 180, "Keep the latest position through backpressure");
    await page.waitForTimeout(20);
    const switched = await page.evaluate(() => {
      log.keys.length = log.input.length = 0;
      const now = performance.now();
      performance.now = () => now;
      move(1, 1);
      move(2, 2);
      const pending = !idleInput();
      setDisplay(2);
      delete performance.now;
      return { pending, idle: idleInput() };
    });
    assert.deepEqual(switched, { pending: true, idle: true });
    await page.waitForTimeout(30);
    assert.equal(await page.evaluate(() => log.input.length), 1, "A queued move cannot cross displays");
    const pendingMove = await page.evaluate(async () => {
      log.keys.length = log.input.length = 0;
      const now = performance.now();
      performance.now = () => now;
      move(1, 1);
      move(2, 2);
      const pending = !idleInput();
      window.blockLock = true;
      await state(true);
      move(3, 3);
      delete performance.now;
      return { pending, idle: idleInput() };
    });
    assert.deepEqual(pendingMove, { pending: true, idle: true }, "A queued position keeps the route busy until canceled");
    await page.waitForTimeout(30);
    assert.deepEqual(await page.evaluate(() => log.input.map(p => p[0])), [0x11],
      "Only the first absolute position belongs to the desktop");
    await page.evaluate(() => {
      window.blockLock = false;
      button(true);
      button(false);
    });
    await page.waitForFunction(() => !!document.pointerLockElement);
    assert.deepEqual(await page.evaluate(() => log.keys), [], "The capture gesture belongs to the browser");
    const orderedAim = await page.evaluate(() => {
      log.keys.length = log.input.length = 0;
      const now = performance.now();
      performance.now = () => now;
      rtc(true);
      move(3, 1);
      move(4, -2);
      button(true);
      move(6, -4);
      wheel();
      button(false);
      move(3.75, 1);
      rtc(false);
      move(0.5, 0);
      const count = log.input.length;
      move(0.5, 0);
      delete performance.now;
      return { rt: log.input, ctrl: log.keys.map(p => p.bytes ?? p.dn), count, idle: idleInput() };
    });
    assert.deepEqual(orderedAim, {
      rt: [[0x10, 0, 3, 0, 1], [0x10, 0, 1, 0, 0]],
      ctrl: [[0x10, 0, 4, 255, 254], true, [0x10, 0, 6, 255, 252], [0x12, 0, 0, 255, 136], false],
      count: 1, idle: true,
    }, "RTC flushes aim before button/wheel and discards old deltas including fractional motion on fallback");
    await page.waitForTimeout(20);
    assert.equal(await page.evaluate(() => log.input.length), 2, "Ordered aim cannot be sent twice");
    const disconnected = await page.evaluate(() => {
      log.keys.length = log.input.length = 0;
      const now = performance.now();
      performance.now = () => now;
      move(3, 1);
      move(4, 2);
      window.dispatchEvent(new KeyboardEvent("keydown", {code:"KeyW"}));
      window.dropRepeat = true;
      window.dispatchEvent(new KeyboardEvent("keydown", {code:"KeyW", repeat:true}));
      window.dropRepeat = false;
      button(true);
      move(5, 3);
      setConnection("error");
      delete performance.now;
      return { idle: idleInput(), locked: !!document.pointerLockElement, keys: log.keys };
    });
    assert.ok(disconnected.idle && !disconnected.locked, "Disconnect releases local controls and pointer lock");
    assert.deepEqual(disconnected.keys, [
      {type:"key", vk:87, down:true}, {type:"mb", btn:0, dn:true},
      {type:"key", vk:87, down:false}, {type:"mb", btn:0, dn:false},
    ]);
    await page.waitForTimeout(20);
    assert.deepEqual(await page.evaluate(() => log.input), [[0x10,0,3,0,1],[0x10,0,4,0,2]],
      "Disconnect discards the remaining aim delta");
    await page.evaluate(async () => {
      await state(false);
      setConnection("connected");
      log.lock.length = log.align.length = log.keyboard = 0;
      log.keys.length = 0;
      dispatchEvent(new KeyboardEvent("keydown", {code:"KeyW", repeat:true}));
      dispatchEvent(new KeyboardEvent("keyup", {code:"KeyW"}));
      button(false);
    });
    assert.deepEqual(await page.evaluate(() => log.keys), [], "Reconnect waits for a fresh press");
    await page.evaluate(async () => {
      log.keys.length = log.input.length = 0;
      await state(false, 1, 1);
      await state(true);
      await state(true);
      move(2, 1);
      move(3, 2);
      await state(false, 65535, 0);
      await state(false, 0, 0);
    });
    if (mode === "desktop") await page.waitForFunction(() => log.align.length === 1);
    const sent = await page.evaluate(() => log);
    assert.deepEqual(sent.lock, mode === "desktop" ? [true] : [true, false]);
    assert.equal(sent.keyboard, mode === "web" ? 1 : 0);
    assert.deepEqual(sent.align, mode === "desktop" ? [{ x: 807, y: 83 }] : []);
    assert.deepEqual(sent.input, [[0x10, 0, 2, 0, 1]]);
    await page.evaluate(async () => {
      await state(true);
      await state(false, -1, 10);
      window.pads = [{ connected: true, axes: [], buttons: [{ pressed: true }] }];
      window.dispatchEvent(new Event("gamepadconnected"));
      window.dispatchEvent(new KeyboardEvent("keydown", { code: "KeyW" }));
      button(true);
      window.dispatchEvent(new KeyboardEvent("keydown", { code: "KeyV", ctrlKey: true }));
      observe();
    });
    await page.waitForFunction(() => window.observing);
    await page.evaluate(async () => {
      finishPaste("private");
      await state(true);
      await state(false, 0, 0);
      move(9, 9);
    });
    assert.equal(await page.evaluate(() => touch.localCursor.element.current), null);
    const stopped = await reads();
    await page.evaluate(() => window.dispatchEvent(new Event("gamepadconnected")));
    assert.equal(await reads(), stopped, "View-only sessions ignore controllers");
    const after = await page.evaluate(() => log);
    assert.deepEqual(after.align, sent.align);
    assert.deepEqual(after.input.slice(0, -1), sent.input);
    assert.equal(after.input.at(-1)[0], 0x13);
    assert.deepEqual(after.keys.map(p => p.type), ["key","mb","gamepad.reset","key","mb","input.reset"]);
    assert.deepEqual(after.keys.slice(3, 5), [{type:"key",vk:87,down:false},{type:"mb",btn:0,dn:false}]);
    assert.ok(after.keys[2].gamepad_seq > new DataView(Uint8Array.from(after.input.at(-1)).buffer).getUint32(14));
    assert.ok(await page.evaluate(() => idleInput()));
    assert.equal(after.lock.length, sent.lock.length * 2);
    await page.close();
  }
  console.log("Smart mouse lock, raw fallback, alignment, queued deltas and view-only clipboard cancellation passed.");
  const page = await browser.newPage();
  page.setDefaultTimeout(3500);
  await page.evaluate(() => {
    window.testMode = "web";
    // Test the real timeout path without a six-second sleep.
    const schedule = window.setTimeout;
    window.setTimeout = (fn, ms, ...args) => {
      if (ms === 6000) window.expire = fn;
      return schedule(fn, ms, ...args);
    };
    window.stroke = (code, down, init = {}) => dispatchEvent(new KeyboardEvent(down ? "keydown" : "keyup", { code, ...init }));
    window.startPaste = (text = "sample", image = false) => {
      log.keys.length = 0;
      stroke("ControlLeft", true, {ctrlKey:true});
      stroke("KeyV", true, {ctrlKey:true});
      const clipboardData = new DataTransfer();
      if (text) clipboardData.setData("text/plain", text);
      if (image) clipboardData.items.add(new File([new Uint8Array(75000)], "local.png", {type:"image/png"}));
      dispatchEvent(new ClipboardEvent("paste", { clipboardData }));
      return log.keys.find(p => p.paste_id)?.paste_id;
    };
    window.release = () => {
      stroke("ControlLeft", false);
      stroke("KeyV", true, {repeat:true});
      stroke("KeyV", false);
    };
    window.keyLog = () => log.keys.filter(p => p.type === "key").map(p => [p.vk, p.down]);
  });
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => window.idleInput !== undefined);
  const id = await page.evaluate(() => {
    const id = startPaste();
    stroke("KeyV", true, {ctrlKey:true,repeat:true});
    release();
    finishPaste("late fallback");
    return id;
  });
  assert.match(id, /^[a-z0-9]{1,32}$/);
  assert.equal(await page.evaluate(() => idleInput()), false);
  await page.evaluate(() => ack("other", true));
  assert.deepEqual(await page.evaluate(() => keyLog()), [[17,true],[17,false]]);
  await page.evaluate(id => ack(id, true), id);
  await page.evaluate(id => ack(id, true), id);
  assert.deepEqual(await page.evaluate(() => keyLog()), [[17,true],[17,false],[17,true],[86,true],[86,false],[17,false]]);
  assert.equal(await page.evaluate(() => log.keys.filter(p => p.type === "clipboard.text").length), 1);
  assert.equal(await page.evaluate(() => idleInput()), true);
  // Ack while the original modifier remains pressed. Only the physical release may lift it.
  await page.evaluate(async () => {
    await ack(startPaste(), true);
    stroke("KeyV", true, {repeat:true,ctrlKey:true});
    release();
  });
  assert.deepEqual(await page.evaluate(() => keyLog()), [[17,true],[86,true],[86,false],[17,false]]);
  for (const action of ["nack", "blur", "hidden", "timeout", "disconnect", "pointer", "send-failed"]) {
    const id = await page.evaluate(async action => {
      window.failWrite = action === "send-failed";
      const id = startPaste();
      window.failWrite = false;
      if (action === "hidden") {
        Object.defineProperty(document, "hidden", {value:true, configurable:true});
        document.dispatchEvent(new Event("visibilitychange"));
        delete document.hidden;
      }
      if (action === "nack") await ack(id, false);
      if (action === "blur") dispatchEvent(new Event("blur"));
      if (action === "timeout") expire();
      if (action === "disconnect") setConnection("error");
      if (action === "pointer") dispatchEvent(new PointerEvent("pointerdown"));
      return id;
    }, action);
    if (action === "disconnect") await page.waitForFunction(() => connection === "error");
    await page.evaluate(async id => { await ack(id, true); release(); }, id);
    assert.deepEqual(await page.evaluate(() => keyLog()), [[17,true],[17,false]], action);
    if (action === "disconnect") {
      await page.evaluate(() => setConnection("connected"));
      await page.waitForFunction(() => connection === "connected");
    }
  }
  await page.evaluate(() => {
    startPaste("cancel", true);
    dispatchEvent(new Event("blur"));
  });
  await page.waitForTimeout(50);
  assert.ok(await page.evaluate(() => !log.keys.some(p => p.type.startsWith("clipboard."))), "Image conversion cannot outlive blur");
  await page.evaluate(() => {
    startPaste("image caption", true);
    release();
    finishPaste("late fallback");
  });
  await page.waitForFunction(() => log.keys.some(p => p.type === "clipboard.image.chunk" && p.paste_id));
  const chunks = await page.evaluate(() => log.keys.filter(p => p.type.startsWith("clipboard.")).map(p => [p.type,p.paste_id]));
  assert.equal(chunks.length, 4);
  assert.ok(chunks.slice(0, -1).every(([,id]) => !id));
  assert.deepEqual(await page.evaluate(() => keyLog()), [[17,true],[17,false]]);
  await page.evaluate(id => ack(id, true), chunks.at(-1)[1]);
  assert.deepEqual(await page.evaluate(() => keyLog().slice(-4)), [[17,true],[86,true],[86,false],[17,false]]);
  await page.evaluate(() => {
    log.keys.length = 0;
    stroke("MetaLeft", true, {metaKey:true});
    stroke("KeyV", true, {metaKey:true});
    stroke("KeyV", false);
    stroke("MetaLeft", false);
    finishPaste("from API");
  });
  await page.waitForFunction(() => log.keys.some(p => p.text === "from API" && p.paste_id));
  await page.evaluate(() => ack(log.keys.at(-1).paste_id, true));
  assert.deepEqual(await page.evaluate(() => keyLog().slice(-4)), [[91,true],[86,true],[86,false],[91,false]]);
  await page.evaluate(() => setAutomatic(false));
  await page.waitForFunction(() => !autoSync);
  await page.evaluate(() => { startPaste(); release(); });
  assert.deepEqual(await page.evaluate(() => log.keys.slice(0,2).map(p => [p.vk, p.down])), [[17,true],[86,true]]);
  assert.ok(await page.evaluate(() => !log.keys.some(p => p.type.startsWith("clipboard."))));
  await page.close();
  console.log("Verified Ctrl/Cmd paste, text and image ack, cancellation, repeats and manual mode.");
} finally {
  await browser.close();
}
