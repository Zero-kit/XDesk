import assert from "node:assert/strict";
import { test } from "node:test";
import { createServer } from "vite";

const settle = () => new Promise(resolve => setImmediate(resolve));
const ticket = { ticket: "single-use" };
const ready = { type: "ws.ready", to: "peer" };

function fixture(t, SignalingSocket) {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const requests = [], sockets = [], seen = [], sent = [];
  const install = (name, value) => {
    const previous = Object.getOwnPropertyDescriptor(globalThis, name);
    Object.defineProperty(globalThis, name, { configurable: true, value });
    t.after(() => {
      if (previous) Object.defineProperty(globalThis, name, previous);
      else delete globalThis[name];
    });
  };
  install("window", { setTimeout, clearTimeout, location: { origin: "https://example.test", search: "" } });
  install("sessionStorage", { getItem: () => null });
  install("localStorage", { getItem: key => key === "xdesk_auth_token" ? "token" : null });
  install("fetch", (url, { signal }) => new Promise((resolve, reject) => {
    requests.push({ url, signal, respond: (data = ticket) => resolve({ ok: true, json: async () => data }), reject });
  }));
  install("WebSocket", class {
    static OPEN = 1;
    readyState = 1;
    constructor(url) {
      this.url = new URL(url);
      sockets.push(this);
    }
    receive(msg) { this.onmessage({ data: JSON.stringify(msg) }); }
    send(raw) { sent.push(JSON.parse(raw)); }
    close() {
      if (this.readyState === 3) return;
      this.readyState = 3;
      this.onclose?.();
    }
  });
  const client = new SignalingSocket("controller");
  client.onMessage(msg => seen.push(msg.type));
  t.after(() => client.close());
  return { client, requests, sockets, seen, sent, tick: ms => t.mock.timers.tick(ms) };
}

test("Web signaling handshake", async t => {
  const vite = await createServer({
    server: { middlewareMode: true, hmr: false, ws: false, watch: null },
    optimizeDeps: { noDiscovery: true },
    logLevel: "error",
  });
  t.after(() => vite.close());
  const { SignalingSocket } = await vite.ssrLoadModule("/src/lib/api.ts");

  await t.test("ticket and ready timeouts back off once, stale events cannot replace the new socket", async t => {
    const { client, sockets, requests, seen, sent, tick } = fixture(t, SignalingSocket);
    client.connect();
    client.connect();
    assert.equal(requests.length, 1);
    tick(10_000);
    assert.equal(requests[0].signal.aborted, true);
    tick(2499);
    assert.equal(requests.length, 1);
    tick(1);
    requests[1].respond();
    await settle();
    const old = sockets[0];
    assert.equal(old.url.searchParams.get("ticket"), ticket.ticket);
    assert.deepEqual([...old.url.searchParams.keys()].sort(), ["role", "ticket"]);
    client.send({ type: "early" });
    assert.deepEqual(sent, []);
    tick(10_000);
    assert.equal(old.readyState, 3);
    old.onerror();
    old.onclose();
    tick(4999);
    assert.equal(requests.length, 2);
    tick(1);
    requests[2].respond();
    requests[0].respond({ ticket: "stale" });
    await settle();
    assert.equal(sockets.length, 2);
    old.receive(ready);
    old.receive({ type: "protocol.error" });
    sockets[1].receive(ready);
    sockets[1].receive(ready);
    client.connect();
    client.send({ type: "rtc.offer" });
    tick(60_000);
    assert.deepEqual(seen, ["ws.ready"]);
    assert.deepEqual(sent, [{ type: "rtc.offer" }]);
    assert.equal(requests.length, 3);
    sockets[1].close();
    tick(2500);
    assert.equal(requests.length, 4);
    client.close();
    assert.ok(requests[3].signal.aborted);
    requests[3].reject(new Error("late failure"));
    await settle();
    tick(60_000);
    assert.equal(requests.length, 4);
  });

  await t.test("invalid server greetings stop retries before any session can be opened", async t => {
    const { client, sockets, requests, seen, tick } = fixture(t, SignalingSocket);
    const invalid = [{}, { type:"rtc.offer" }, { type:"ws.ready" }, { ...ready, to:0 }, { ...ready, to:"" }];
    for (const [i, message] of invalid.entries()) {
      client.connect();
      requests[i].respond();
      await settle();
      sockets[i].receive(message);
      sockets[i].receive(ready);
      tick(60_000);
      assert.equal(requests.length, i + 1);
    }
    assert.deepEqual(seen, Array(invalid.length).fill("protocol.error"));
  });

  await t.test("close and manual retry invalidate old requests, sockets and scheduled reconnects", async t => {
    const { client, sockets, requests, seen, tick } = fixture(t, SignalingSocket);
    client.connect();
    client.close();
    client.connect();
    requests[0].reject(new Error("old"));
    requests[1].respond();
    await settle();
    sockets[0].onerror();
    sockets[0].onclose();
    client.connect();
    requests[2].respond();
    await settle();
    sockets[1].receive(ready);
    sockets[0].receive({ type: "stale" });
    tick(60_000);
    assert.equal(requests.length, 3);
    assert.deepEqual(seen, ["ws.ready"]);
    sockets[1].close();
    client.close();
    tick(60_000);
    assert.equal(requests.length, 3);
  });
});
