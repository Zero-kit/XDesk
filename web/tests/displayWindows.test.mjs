import { test } from "node:test";
import assert from "node:assert/strict";
import { streamOptions, streamUrl } from "../src/lib/displayWindows.ts";

test("display windows preserve device ID and never reopen the launcher", () => {
  globalThis.location = new URL("https://example.test/desk?workspace=old");
  globalThis.window = {};
  const device = { id: "screen & host", name: "Host" };
  const url = new URL(streamUrl(device, { display: 4294967295, secondary: true }));
  assert.equal(url.pathname, "/desk");
  assert.equal(url.searchParams.get("stream"), device.id);
  assert.equal(url.searchParams.has("workspace"), false);
  globalThis.location = url;
  assert.deepEqual(streamOptions(), {display:4294967295, secondary:true, extend:false});
  globalThis.location = new URL(streamUrl(device, {extend:true, secondary:true}));
  assert.deepEqual(streamOptions(), {display:undefined, extend:true, secondary:true});
  window.__XDESK_STREAM_OPTIONS__ = {display: 37};
  assert.deepEqual(streamOptions(), {display:37});
});

test("stream windows accept the same device ID through web and desktop launchers", async () => {
  const { streamDeviceId } = await import("../src/lib/displayWindows.ts");
  globalThis.window = { location: { search: "?stream=a%2Fb" } };
  assert.equal(streamDeviceId(), "a/b");
  window.location.search = "";
  window.__XDESK_STREAM_DEVICE_ID__ = "a/b";
  assert.equal(streamDeviceId(), "a/b");
});
