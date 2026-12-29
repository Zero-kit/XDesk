import { test } from "node:test";
import assert from "node:assert/strict";
import { rtcTiming } from "../src/lib/rtcTiming.ts";
import { VideoWatch, videoRecovery, waitForVideoFrame } from "../src/lib/videoWatch.ts";

test("waiting for input does not inflate first picture latency", () => {
  const watch = new VideoWatch(100);
  watch.noteFrame(170);
  assert.equal(watch.awaitingFirstFrame, true);
  assert.equal(watch.firstFrameMs, 70);
  assert.equal(watch.show(700), true);
  assert.equal(watch.firstFrameMs, 70);
});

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

test("missing pictures prefer chroma recovery, then RTC only for an automatic relay start", () => {
  for (const [auto, relayFirst, pending, expected] of [
    [true, true, true, "chroma-fallback"], [true, true, false, "try-rtc"],
    [false, true, false, "capture.restart"], [true, false, false, "capture.restart"],
  ]) {
    const watch = new VideoWatch(0);
    watch.start(0);
    if (pending) watch.packet(10);
    const next = now => videoRecovery(watch, now, auto, relayFirst, () => true);
    assert.equal(next(3000), "keyframe.req");
    assert.equal(next(6000), expected);
    assert.equal(next(10000), "reconnect");
  }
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
