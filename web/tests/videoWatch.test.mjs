import { test } from "node:test";
import assert from "node:assert/strict";
import { rtcTiming } from "../src/lib/rtcTiming.ts";
import { VideoWatch, waitForVideoFrame } from "../src/lib/videoWatch.ts";

test("no frame, recovery and idle desktop", () => {
  const w = new VideoWatch(100);
  w.start(0);
  assert.equal(w.next(2999), undefined);
  assert.equal(w.next(3000), "keyframe.req");
  assert.equal(w.next(5999), undefined);
  assert.equal(w.next(6000), "capture.restart");
  assert.equal(w.next(10000), "reconnect");
  assert.equal(w.next(11000), undefined);
  assert.ok(w.show(12000));
  assert.equal(w.firstFrameMs, 11900);
  w.demandOnly = true;
  assert.equal(w.next(90000), undefined);
  w.packet(91000);
  assert.equal(w.next(92000), undefined);
  assert.equal(w.next(94000), "keyframe.req");
  w.resume(130000);
  assert.equal(w.next(130001), undefined);
  assert.ok(w.show(130002));
  assert.equal(w.firstFrameMs, 11900);
  w.failed = true;
  assert.equal(w.next(150000), undefined);
});

test("RTC delay averages use independent counters and reset at stream boundaries", () => {
  const base = { ssrc: 1, jitterBufferDelay: 10, jitterBufferEmittedCount: 300, totalDecodeTime: 3, framesDecoded: 295 };
  const now = { ssrc: 1, jitterBufferDelay: 11, jitterBufferEmittedCount: 350, totalDecodeTime: 3.25, framesDecoded: 335 };
  assert.equal(rtcTiming(now, base).jitterMs, 20);
  assert.equal(rtcTiming(now, base).decodeMs, 6.25);
  for (const prev of [now, undefined, { ...base, ssrc: 2 }, { ...now, framesDecoded: 350 }]) {
    assert.equal(rtcTiming(now, prev).decodeMs, undefined);
  }
});

test("legacy video readiness requires current pixels and respects cancellation", () => {
  const video = Object.assign(new EventTarget(), { videoWidth: 0, readyState: 0 });
  let frames = 0;
  waitForVideoFrame(video, () => frames++);
  video.dispatchEvent(new Event("loadeddata"));
  assert.equal(frames, 0);
  Object.assign(video, { videoWidth: 800, readyState: 2 });
  video.dispatchEvent(new Event("playing"));
  video.dispatchEvent(new Event("loadeddata"));
  waitForVideoFrame(video, () => frames++)();
  video.dispatchEvent(new Event("playing"));
  assert.equal(frames, 1);
});
