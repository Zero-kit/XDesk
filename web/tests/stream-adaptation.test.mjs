import { directIceServers, offerCodec, relayCodec, hdrCompatible } from "../src/lib/videoNegotiation.ts";
import { RelaySender } from "../src/lib/wsRelaySender.ts";
import assert from "node:assert/strict";
import test from "node:test";
import { RelayVideo } from "../src/lib/wsRelayVideo.ts";
import { WS_DECODE_BACKLOG, WS_KEY_RETRY_MS } from "../src/lib/wsRelayCodec.ts";
import { GamepadReports, gamepadIdle } from "../src/lib/gamepadReports.ts";
import { AbsolutePointer, encodeGamepad, WheelAccumulator } from "../src/lib/inputBinary.ts";
import { getTargetBitrateKbps, hourlyVideoMB } from "../src/lib/streamPresets.ts";
import { receivedMediaDelta } from "../src/lib/mediaUsage.ts";

test("the local video limit can only lower the negotiated route preset", () => {
  assert.equal(getTargetBitrateKbps("original", false, 1500), 1500);
  assert.equal(getTargetBitrateKbps("balanced", true, 5000), 5000);
  assert.equal(getTargetBitrateKbps("balanced", true, 10000), getTargetBitrateKbps("balanced", true));
  assert.equal(getTargetBitrateKbps("eco", false, 10), 1200);
});

test("hourly usage estimates reflect decimal units and the selected limit", () => {
  assert.equal(hourlyVideoMB(getTargetBitrateKbps("original", false, 1500)), 675);
  assert.equal(hourlyVideoMB(2000), 900);
  assert.equal(hourlyVideoMB(35000), 15750);
});

test("a late stats poll or reconnect cannot double count received media", () => {
  const pc = {};
  const sample = bytes => new Map([
    ["v", {type:"inbound-rtp", kind:"video", bytesReceived:bytes}],
    ["a", {type:"inbound-rtp", kind:"audio", bytesReceived:30}],
    ["pair", {type:"candidate-pair", bytesReceived:990}],
  ]);
  assert.equal(receivedMediaDelta(pc, sample(300)), 330);
  assert.equal(receivedMediaDelta(pc, sample(310)), 10);
  assert.equal(receivedMediaDelta(pc, sample(200)), 0);
  assert.equal(receivedMediaDelta(pc, sample(310)), 0);
  assert.equal(receivedMediaDelta({}, sample(100)), 130);
});

test("absolute pointer shares button and movement sequence and skips zero", () => {
  const pointer = new AbsolutePointer();
  assert.deepEqual([...pointer.move(0.25, 0.75)], [0x11, 0x40, 0, 0xbf, 0xff, 0, 0, 0, 1]);
  assert.deepEqual(JSON.parse(pointer.button(1, true, 0.1, 0.2)), {
    type: "mb", has_xy: true, pointer_seq: 2, x: 0.1, y: 0.2, btn: 1, dn: true,
  });
  assert.equal(pointer.move(0.75, 0.5)[8], 3);
  pointer.sequence = 0xffff_fffe;
  assert.equal(JSON.parse(pointer.button(1, false, 0.2, 0.4)).pointer_seq, 0xffff_ffff);
  assert.deepEqual([...pointer.move(0, 1)], [0x11, 0, 0, 255, 255, 0, 0, 0, 1]);
});

test("gamepad frame matches the Go protocol vector, including signed axes and sequence", () => {
  const packet = encodeGamepad([2, 0x9401, 200, 15, -32768, 32767, -1234, 5678], 0x12345678);
  assert.deepEqual([...packet], [0x13, 2, 0x94, 1, 200, 15, 0x80, 0, 0x7f, 0xff, 0xfb, 0x2e, 0x16, 0x2e, 0x12, 0x34, 0x56, 0x78]);
});

test("retries repeat only the latest neutral state, preserving its sequence", () => {
  const pads = new GamepadReports();
  const report = btn => [0, btn, 0, 0, 0, 0, 0, 0];
  assert.equal(gamepadIdle(0, 4, 0, 2048, -2048), true);
  assert.equal(gamepadIdle(0, 5, 0, 0, 0), false);
  const press = pads.update(report(1), false, 0);
  assert.equal(press.length, 18);
  assert.equal(new DataView(press.buffer).getUint32(14), 1);
  assert.equal(pads.idle, false);
  const release = pads.update(report(0), false, 30);
  assert.equal(press[3], 1);
  assert.equal(release.length, 18);
  assert.equal(new DataView(release.buffer).getUint32(14), 2);
  assert.equal(pads.idle, true);
  const sent = [];
  for (const now of [40, 69, 70, 120, 149, 150, 500]) pads.retry(now, pkt => sent.push([now, pkt]));
  assert.deepEqual(sent, [[70, release], [150, release]]);
  assert.equal(pads.update([0, 0, 0, 0, 2048, -2048, 0, 0], false, 510), undefined);
  assert.equal(pads.reset(), 3);
  pads.update(report(2), true, 600);
  pads.retry(900, () => assert.fail("WS is reliable"));
});

test("an unopened relay socket retries the last report after a failed send", () => {
  const pads = new GamepadReports();
  const state = pads.update([1, 1, 0, 0, 0, 0, 0, 0], true, 0);
  pads.sendFailed(state);
  const sent = [];
  pads.retry(40, packet => sent.push(packet));
  pads.reset();
  pads.retry(120, packet => sent.push(packet));
  assert.deepEqual(sent, [state]);
});

test("shared relay decoder clears stale frames and retries a lost recovery request without a burst", t => {
  const decoded = [], requests = [];
  let now = 0;
  class VideoDecoder {
    decodeQueueSize = 0;
    configure() { this.state = "configured"; }
    decode(chunk) { this.decodeQueueSize++; decoded.push(chunk.timestamp); }
    close() { this.state = "closed"; }
  }
  const chunk = class { constructor(packet) { Object.assign(this, packet); } };
  installGlobals(t, { VideoDecoder, EncodedVideoChunk: chunk });
  t.mock.method(performance, "now", () => now);
  const video = new RelayVideo({ getContext: type => type === "2d" ? {} : null }, msg => requests.push(msg));
  const frame = (tsMs, key = false) => video.push(new Uint8Array([1, +key, 0, 0, 0, tsMs, 0, 0, 1, key ? 0x65 : 0x41]));
  for (let i = 0; i < WS_DECODE_BACKLOG; i++) frame(i, i === 0);
  frame(100);
  frame(110);
  now = WS_KEY_RETRY_MS;
  frame(120);
  assert.deepEqual(requests, ["keyframe.req", "keyframe.req"]);
  assert.equal(decoded.length, WS_DECODE_BACKLOG);
  frame(130, true);
  frame(140);
  assert.deepEqual(decoded.slice(-2), [130000, 140000]);
  for (let i = 2; i < WS_DECODE_BACKLOG; i++) frame(140 + i);
  frame(200, true);
  assert.equal(decoded.at(-1), 200000);
  assert.equal(requests.length, 2, "key already available");
});

function installGlobals(t, globals) {
  for (const [key, value] of Object.entries(globals)) {
    const previous = globalThis[key];
    globalThis[key] = value;
    t.after(() => previous === undefined ? delete globalThis[key] : globalThis[key] = previous);
  }
}

test("relay only reports painted frames and closes retired frames", t => {
  const events = [], drawn = [], closed = [], decoders = [];
  let raf;
  installGlobals(t, {
    VideoDecoder: class {
      constructor(callbacks) { decoders.push(callbacks); }
      configure() { this.state = "configured"; }
      decode() {}
      close() { this.state = "closed"; }
    },
    EncodedVideoChunk: class {},
    requestAnimationFrame: cb => { raf = cb; return 1; },
    cancelAnimationFrame: () => { raf = null; },
  });
  const canvas = { getContext: type => type === "2d" ? { drawImage: frame => drawn.push(frame.id) } : null };
  const video = new RelayVideo(canvas, e => events.push(e));
  const key = flags => new Uint8Array([1, flags, 0, 0, 0, 1, 0, 0, 1, 0x65]);
  const frame = id => ({ id, displayWidth: 1920, displayHeight: 1080, close: () => closed.push(id) });
  video.push(key(1));
  decoders[0].output(frame(1));
  decoders[0].output(frame(2));
  assert.deepEqual(closed, [1]);
  assert.deepEqual(events, []);
  raf();
  assert.deepEqual(drawn, [2]);
  assert.deepEqual(events, ["presented"]);
  assert.equal(canvas.width, 1920);
  video.push(key(3));
  decoders[0].output(frame(3));
  decoders[1].output(frame(4));
  decoders[1].error();
  raf();
  assert.deepEqual(drawn, [2]);
  assert.deepEqual(events, ["presented", "codec.failed", "keyframe.req"]);
  video.push(key(1));
  decoders[2].output(frame(5));
  video.close();
  assert.equal(raf, null);
  assert.deepEqual(closed, [1, 2, 3, 4, 5]);
});

test("an unusable AV1 decoder falls back to H.264 and tries hardware again", t => {
  const attempts = [], events = [];
  installGlobals(t, {
    VideoDecoder: class {
      configure({ codec, hardwareAcceleration }) {
        attempts.push([codec.split(".")[0], hardwareAcceleration]);
        if (codec.startsWith("av01")) throw new DOMException("AV1 missing", "NotSupportedError");
        this.state = "configured";
      }
      decode() {}
      close() { this.state = "closed"; }
    },
    EncodedVideoChunk: class {},
  });
  const video = new RelayVideo({ getContext: type => type === "2d" ? {} : null }, e => events.push(e));
  const key = flags => new Uint8Array([1, flags, 0, 0, 0, 1, 0, 0, 1, 0x65]);
  video.push(key(5));
  assert.deepEqual(events, ["codec.failed", "keyframe.req"]);
  video.push(key(1));
  assert.deepEqual(attempts, [["av01", "prefer-hardware"], ["av01", "no-preference"], ["avc1", "prefer-hardware"]]);
  video.close();
});

test("High 4:4:4 rejection recovers with AVC 4:2:0 without giving up hardware decode", t => {
  const attempts = [], events = [];
  installGlobals(t, {
    VideoDecoder: class {
      configure({ codec, hardwareAcceleration }) {
        attempts.push([codec, hardwareAcceleration]);
        if (codec.startsWith("avc1.f4")) throw new DOMException("High 444", "NotSupportedError");
        this.state = "configured";
      }
      decode() {}
      close() { this.state = "closed"; }
    },
    EncodedVideoChunk: class {},
  });
  const video = new RelayVideo({ getContext: type => type === "2d" ? {} : null }, e => events.push(e));
  const key = profile => new Uint8Array([1, 1, 0, 0, 0, 1, 0, 0, 1, 0x67, profile, 0, 0x1f]);
  video.push(key(244));
  assert.deepEqual(events, ["chroma.failed", "keyframe.req"]);
  video.push(key(100));
  assert.deepEqual(attempts, [
    ["avc1.f4001f", "prefer-hardware"], ["avc1.f4001f", "no-preference"], ["avc1.64001f", "prefer-hardware"],
  ]);
  video.close();
});

test("relay wire frames share storage without leaking stale bytes or truncating UTF-8", t => {
  installGlobals(t, { WebSocket: { OPEN: 1 } });
  const sender = new RelaySender();
  const wire = [], views = [];
  const ws = { readyState: 1, send(frame) { wire.push(frame.slice()); views.push(frame); } };
  for (const n of [5, 9, 18, 9, 32769, 32768, 34000, 5]) {
    const body = new Uint8Array(n).fill(n & 255);
    assert.ok(sender.send(ws, 4, body));
    assert.equal(wire.at(-1)[0], 4);
    assert.deepEqual(wire.at(-1).subarray(1), body);
  }
  assert.equal(views[0], views.at(-1));
  assert.equal(views[1], views[3]);
  assert.equal(views[4].buffer, views[5].buffer);
  for (const message of ["遥控🖱", "键".repeat(682), "键".repeat(683), "go"]) {
    assert.ok(sender.send(ws, 3, message));
    assert.equal(wire.at(-1)[0], 3);
    assert.equal(new TextDecoder().decode(wire.at(-1).subarray(1)), message);
  }
  ws.send = () => { throw new Error("closed"); };
  assert.equal(sender.send(ws, 3, "go"), false);
});

test("HDR10 cannot be selected for AVC, AV1, text mode or TURN", () => {
  const base = { chroma:"420", codec:"auto", transportMode:"auto" };
  assert.ok(hdrCompatible(base));
  assert.ok(hdrCompatible({ ...base, codec:"h265", transportMode:"ws-relay" }));
  for (const incompatible of [{codec:"av1"}, {codec:"h264"}, {chroma:"444"}, {transportMode:"turn"}]) {
    assert.equal(hdrCompatible({ ...base, ...incompatible }), false);
  }
});

test("RTC advertises only offered codecs, independently from WebCodecs", async t => {
  const sdp = "v=0\r\na=rtpmap:116 H265/90000\r\na=rtpmap:123 av1/90000\r\n";
  assert.equal(offerCodec("auto", sdp), "h265");
  assert.equal(offerCodec("av1", sdp), "av1");
  assert.equal(offerCodec("h264", sdp), "h264");
  assert.equal(offerCodec("av1", "a=rtpmap:12 H264/90000"), "h264");
  assert.equal(offerCodec("av1", "a=fmtp:42 test=AV1/90000"), "h264");
  installGlobals(t, { VideoDecoder: { isConfigSupported: async config => ({ supported: config.codec.startsWith("av01") }) } });
  assert.equal(await relayCodec("auto"), "h264");
  assert.equal(await relayCodec("av1"), "av1");
  assert.equal(await relayCodec("h264"), "h264");
  globalThis.VideoDecoder.isConfigSupported = () => { throw Error("unsupported"); };
  assert.equal(await relayCodec("av1"), "h264");
});

test("precision wheels preserve both axes across pixel, line and page modes", () => {
  const wheel = new WheelAccumulator();
  const axis = (packet, i) => packet ? new DataView(packet.buffer).getInt16(i) : 0;
  let x = 0, y = 0;
  for (let i = 0; i < 100; i++) {
    const packet = wheel.take(0, 0.25, -0.5);
    x += axis(packet, 1);
    y += axis(packet, 3);
  }
  assert.deepEqual([x, y], [30, 60]);
  assert.equal(axis(wheel.take(1, -3, 0), 1), -120);
  assert.equal(axis(wheel.take(2, 0, 1), 3), -960);
  assert.equal(wheel.take(0, 0, 0.3), null);
  wheel.clear();
  assert.equal(wheel.take(0, 0, 0.3), null);
  assert.equal(wheel.take(0, 0, NaN), null);
});


test("direct probes retain STUN and leave foreground TURN credentials untouched", () => {
  const mixed = {urls:["turn:relay:3478", "stun:host:3478?transport=udp"], username:"user", credential:"pass"};
  assert.deepEqual(directIceServers([mixed, {urls:"turns:tls:443"}, {urls:"stuns:[::1]:5349"}]),
    [{urls:["stun:host:3478"]}, {urls:["stuns:[::1]:5349"]}]);
  assert.equal(mixed.urls.length, 2);
  assert.equal(mixed.credential, "pass");
});
