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
  globalThis.location = new URL(streamUrl({ ...device, os: "Android 14" }, {viewOnly:true}));
  assert.equal(streamOptions().mobileShare, true);
  assert.equal(streamOptions().viewOnly, true);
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


test("closing detached views restores the tab only after its last window closes", async () => {
  const { finishDisplayDetach } = await import("../src/lib/displayWindows.ts");
  const pending = new Map([["first", 2], ["second", 2], ["other", 3]]);
  assert.equal(finishDisplayDetach(pending, "first", 3), false);
  assert.equal(pending.size, 3);
  assert.equal(finishDisplayDetach(pending, "first", 2), false);
  assert.equal(finishDisplayDetach(pending, "second", 2), true);
  assert.equal(finishDisplayDetach(pending, "second", 2), false);
  assert.deepEqual([...pending], [["other", 3]]);
});

test("creation offers common presets and preserves uncommon driver modes", async () => {
  const { extensionModeChoices } = await import("../src/lib/displayWindows.ts");
  const common = { width: 1920, height: 1080, refresh_rate: 120 };
  const uncommon = { width: 3440, height: 1440, refresh_rate: 165 };
  assert.equal(extensionModeChoices([], null).presets.length, 5);
  const modes = [common, uncommon];
  assert.deepEqual(extensionModeChoices([
    { id: 2, managed: true, modes },
    { id: 3, managed: false, modes: [uncommon] },
  ], 2), { presets: [common], supported: modes });
});


test("display snapshots carry an authoritative empty inventory and validate active IDs", async () => {
  const { readDisplayEvent } = await import("../src/lib/displayProtocol.ts");
  for (const displays of [null, []]) {
    assert.deepEqual(readDisplayEvent({type:"displays.list", displays, active_id: 42}),
      {type:"snapshot", displays:[], activeId:null});
  }
  const displays = [{id: 4294967294}];
  assert.deepEqual(readDisplayEvent({type:"displays.list", displays, active_id: 4294967294}),
    {type:"snapshot", displays, activeId:4294967294});
  assert.deepEqual(readDisplayEvent({type:"display.operation_done", id:"3"}), {type:"operationDone", id:"3"});
  assert.equal(readDisplayEvent({type:"cursor.shape", id:"3"}), undefined);
});
