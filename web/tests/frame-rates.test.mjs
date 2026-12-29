import assert from "node:assert/strict";
import test from "node:test";
import { CompositorCounter, rtcFrameRates } from "../src/lib/frameRates.ts";

const base = { id: "track", ssrc: 1, timestamp: 1000, framesReceived: 300, framesDecoded: 288, framesRendered: 120 };
const current = { ...base, timestamp: 1500, framesReceived: 375, framesDecoded: 360, framesRendered: 150 };

test("video stages follow independent RTP counters and the report timestamp", () => {
  assert.deepEqual(rtcFrameRates(current, base, 1.1), {
    receivedFps: 150, decodedFps: 144, fps: 60, presentationSource: "rendered",
  });
  const idle = rtcFrameRates({ ...current, framesRendered: 120 }, base, 0.5);
  assert.equal(idle.fps, 0);
  assert.equal(idle.decodedFps, 144);
  for (const change of [{ ssrc: 2 }, { id: "second" }, { timestamp: 1000 }, { timestamp: 5000 }]) {
    const restart = rtcFrameRates({ ...current, ...change }, base, 0.5);
    assert.deepEqual([restart.receivedFps, restart.decodedFps, restart.fps], [null, null, null]);
  }
  const reset = rtcFrameRates({ ...current, framesRendered: 1 }, base, 0.5);
  assert.equal(reset.fps, null);
  assert.equal(reset.decodedFps, 144);
});

test("missing rendering stats never promote decoded frames into presentation FPS", () => {
  const prev = { ...base, framesRendered: undefined };
  const next = { ...current, framesRendered: undefined };
  const missing = rtcFrameRates(next, prev, 1);
  assert.equal(missing.decodedFps, 144);
  assert.equal(missing.fps, null);
  assert.equal(missing.presentationSource, undefined);
  const compositor = rtcFrameRates(next, prev, 1, 81, 21);
  assert.equal(compositor.fps, 60);
  assert.equal(compositor.presentationSource, "compositor");
  assert.equal(rtcFrameRates(next, base, 1, 81, 21).fps, null);
  assert.equal(rtcFrameRates(current, prev, 1, 81, 21).fps, null);
});

test("late compositor callbacks cannot publish counts for a replaced stream", () => {
  const callbacks = [], cancelled = [];
  const video = {
    srcObject: {},
    requestVideoFrameCallback(cb) { return callbacks.push(cb); },
    cancelVideoFrameCallback(id) { cancelled.push(id); },
  };
  const counter = new CompositorCounter();
  assert.equal(counter.read(video), undefined);
  assert.equal(counter.read(video), undefined);
  assert.equal(callbacks.length, 1);
  video.srcObject = {};
  assert.equal(counter.read(video), undefined);
  callbacks[0](0, { presentedFrames: 100 });
  assert.equal(counter.read(video), undefined);
  callbacks[1](0, { presentedFrames: 2 });
  assert.equal(counter.read(video), 2);
  counter.clear();
  assert.deepEqual(cancelled, [1, 3]);
  callbacks[2](0, { presentedFrames: 3 });
  assert.equal(counter.read(video), undefined);
  counter.clear();
});
