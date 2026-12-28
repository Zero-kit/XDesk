import assert from "node:assert/strict";
import { test } from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";

// Get independent refs and event handlers without opening live connections.
function mount(hook, ...args) {
  let result;
  function Fixture() {
    result = hook(...args);
    return null;
  }
  renderToStaticMarkup(createElement(Fixture));
  return result;
}

test("stream session boundaries", async t => {
  const vite = await createServer({
    server: { middlewareMode: true, hmr: false, ws: false, watch: null },
    optimizeDeps: { noDiscovery: true },
    logLevel: "error",
  });
  t.after(() => vite.close());
  const { useStreamChannels } = await vite.ssrLoadModule("/src/hooks/useStreamChannels.ts");
  const { useStreamClipboard } = await vite.ssrLoadModule("/src/hooks/useStreamClipboard.ts");
  const { useStreamAudio } = await vite.ssrLoadModule("/src/hooks/useStreamAudio.ts");

  await t.test("WS worker takes exclusive ownership of the received packet", async () => {
    const { WSRelayPlayer } = await vite.ssrLoadModule("/src/lib/wsRelayPlayer.ts");
    const player = Object.create(WSRelayPlayer.prototype);
    let received;
    player.videoWorker = { postMessage: (data, transfer) => { received = structuredClone(data, { transfer }); } };
    const bytes = [1, 3, 0, 0, 0, 10, 0, 0, 1, 0x65];
    const packet = new Uint8Array(bytes);
    player.handleVideoFrame(packet);
    assert.equal(packet.byteLength, 0);
    assert.deepEqual([...new Uint8Array(received)], bytes);
    assert.equal(player.activeCodecLabel, "H.265");
  });

  await t.test("switching to relay never sends through stale peer channels", () => {
    const a = mount(useStreamChannels);
    const b = mount(useStreamChannels);
    const sent = [];
    const packet = new Uint8Array([1, 2]);
    a.ctrlChRef.current = { readyState: "open", bufferedAmount: 15, send: s => sent.push(s) };
    a.inputRtRef.current = { readyState: "open", send: data => sent.push(data) };
    assert.ok(a.sendCtrl("peer"));
    assert.ok(a.sendInputRt(packet));
    assert.equal(a.buffered(), 15);
    a.inputRtRef.current.send = a.ctrlChRef.current.send = () => { throw new DOMException("queue full", "OperationError"); };
    assert.equal(a.sendCtrl("late"), false);
    assert.equal(a.sendInputRt(packet), false);
    a.transportModeRef.current = "ws-relay";
    assert.equal(a.sendCtrl("stale"), false);
    assert.equal(a.sendInputRt(packet), false);
    a.wsRelayRef.current = {
      bufferedAmount: 8,
      sendCtrl(s) { sent.push(s); return true; },
      sendInputBinary(data) { sent.push(data); return true; },
    };
    assert.ok(a.sendCtrl("relay"));
    assert.ok(a.sendInputRt(packet));
    assert.equal(a.buffered(), 8);
    a.wsRelayRef.current.sendInputBinary = () => false;
    assert.equal(a.sendInputRt(packet), false);
    assert.equal(b.buffered(), 0);
    assert.equal(b.sendCtrl("other"), false);
    assert.deepEqual(sent, ["peer", packet, "relay", packet]);
  });

  await t.test("disabled sync still permits explicit typing and isolates pending text", async t => {
    const sent = [];
    const descriptor = Object.getOwnPropertyDescriptor(navigator, "clipboard");
    Object.defineProperty(navigator, "clipboard", {
      configurable: true, value: { readText: async () => "sample", writeText: async () => {} },
    });
    t.after(() => {
      if (descriptor) Object.defineProperty(navigator, "clipboard", descriptor);
      else delete navigator.clipboard;
    });
    const send = raw => sent.push(JSON.parse(raw));
    const a = mount(useStreamClipboard, "off", send, () => {});
    const b = mount(useStreamClipboard, "text_only", send, () => {});
    assert.equal(a.autoClip, false);
    assert.equal(b.autoClip, true);
    await a.syncClipboardNow();
    await a.typeClipboardNow();
    await b.syncClipboardNow();
    assert.deepEqual(sent, [{ type: "input.type", text: "sample" }, { type: "clipboard.text", text: "sample" }]);
    b.pendingClip.current = "new";
    await b.receiveClipboard("old");
    assert.equal(b.pendingClip.current, "new");
    await b.receiveClipboard("new");
    assert.equal(b.pendingClip.current, "");
    assert.equal(a.lastSyncedClipRef.current, "");
  });

  await t.test("autoplay retry runs once and ignores a late rejection after switching", async () => {
    let attempts = 0;
    const video = { muted: true, play() { attempts++; return Promise.reject(new Error("blocked")); } };
    const transport = { current: "p2p" };
    const audio = mount(useStreamAudio, false, { current: video }, transport, { current: null });
    audio.autoplayMutedRef.current = true;
    audio.unlockAutoplayAudio();
    audio.unlockAutoplayAudio();
    transport.current = "ws-relay";
    await Promise.resolve();
    assert.equal(video.muted, false);
    assert.equal(attempts, 1);
  });
});
