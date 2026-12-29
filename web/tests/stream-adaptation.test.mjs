import { av1FrameCodec, av1ProbeCodec } from "../src/lib/av1.ts";
import { decodeTarget, directIceServers, offerCodec, relayProfile, autoAV1Candidate, hdrCompatible, CodecSession } from "../src/lib/videoNegotiation.ts";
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
  assert.deepEqual(events, ["decoded", "decoded"]);
  raf();
  assert.deepEqual(drawn, [2]);
  assert.deepEqual(events, ["decoded", "decoded", "presented"]);
  assert.equal(canvas.width, 1920);
  video.push(key(3));
  decoders[0].output(frame(3));
  decoders[1].output(frame(4));
  decoders[1].error();
  raf();
  assert.deepEqual(drawn, [2]);
  assert.deepEqual(events, ["decoded", "decoded", "presented", "decoded", "codec.failed", "keyframe.req"]);
  video.push(key(1));
  decoders[2].output(frame(5));
  assert.deepEqual(closed, [1, 3, 4], "the last presented frame is retained for screenshots");
  video.close();
  assert.equal(raf, null);
  assert.deepEqual(closed, [1, 3, 4, 5, 2]);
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
  const video = new RelayVideo({ getContext: type => type === "2d" ? {} : null }, e => events.push(e), false, true);
  const key = flags => new Uint8Array([1, flags, 0, 0, 0, 1, 0, 0, 1, 0x65]);
  video.push(key(5));
  assert.deepEqual(events, ["av1.failed", "keyframe.req"]);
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
  for (const incompatible of [{codec:"av1"}, {codec:"h264"}, {chroma:"444"}, {transportMode:"turn"}, {transportMode:"unknown"}]) {
    assert.equal(hdrCompatible({ ...base, ...incompatible }), false);
  }
});

const target = decodeTarget("1920x1080", 144, 120, 6000);

test("RTC advertises only offered codecs, independently from WebCodecs", async t => {
  const sdp = "v=0\r\na=rtpmap:116 H265/90000\r\na=rtpmap:123 av1/90000\r\n";
  assert.equal(offerCodec("auto", sdp), "h265");
  assert.equal(offerCodec("av1", sdp), "av1");
  assert.equal(offerCodec("av1", "a=rtpmap:116 H265/90000"), "h265");
  assert.equal(offerCodec("h264", sdp), "h264");
  assert.equal(offerCodec("av1", "a=rtpmap:12 H264/90000"), "h264");
  assert.equal(offerCodec("av1", "a=fmtp:42 test=AV1/90000"), "h264");
  installGlobals(t, { VideoDecoder: { isConfigSupported: async config => ({ supported: config.codec.startsWith("av01") }) } });
  assert.equal((await relayProfile("auto", false, target)).codec, "h264");
  assert.equal((await relayProfile("av1", false, target)).codec, "av1");
  assert.equal((await relayProfile("h264", false, target)).codec, "h264");
  globalThis.VideoDecoder.isConfigSupported = () => { throw Error("unsupported"); };
  assert.equal((await relayProfile("av1", false, target)).codec, "h264");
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

test("auto AV1 uses display dimensions, refresh, bitrate, and actual bitstream level", () => {
  assert.ok(autoAV1Candidate("Windows amd64", "eco", 0));
  assert.ok(autoAV1Candidate("linux", "original", 12000));
  assert.ok(autoAV1Candidate("windows", "balanced", 0));
  assert.ok(!autoAV1Candidate("windows", "original", 0));
  assert.ok(autoAV1Candidate("windows", "original", 0, true));
  assert.ok(!autoAV1Candidate("darwin", "eco", 1500, true));
  assert.deepEqual(target, {width:1920, height:1080, framerate:120, bitrate:6000000});
  assert.equal(av1ProbeCodec(target), "av01.0.12M.08");
  assert.equal(av1ProbeCodec(decodeTarget("1920×1080", 60, 120, 6000)), "av01.0.09M.08");
  assert.equal(av1ProbeCodec(decodeTarget("", 0, 30, 35000)), "av01.0.13M.08");
  assert.equal(av1ProbeCodec(decodeTarget("3840x2160", 144, 120, 35000)), "av01.0.14M.08");
  assert.equal(av1ProbeCodec(decodeTarget("2560x1440", 144, 144, 12000)), "av01.0.13M.08");
  assert.equal(av1ProbeCodec(decodeTarget("30000x30000", 144, 144, 12000)), undefined);
  // Shared fixtures from server/internal/stream/av1_test.go, including timing info and a decoder model.
  for (const [hex, codec] of [
    ["0a0e0000004eabbfc37009c040404051", "av01.0.09H.08"],
    ["0a1f0400000004000000f38c0000000400800011802155dfe1b804e02020202880", "av01.0.08H.08"],
    ["0a0f0000006eefbfe1bc02701010101440", "av01.0.13H.08"],
  ]) {
    const data = Buffer.from("1200" + hex, "hex");
    assert.equal(av1FrameCodec(data), codec);
    for (let n = 0; n < data.length; n++) assert.equal(av1FrameCodec(data.subarray(0, n)), undefined);
    assert.equal(av1FrameCodec(Buffer.from("320110" + hex, "hex")), undefined);
  }
  assert.equal(av1FrameCodec(Buffer.from("0a808080808080", "hex")), undefined);
});

test("automatic AV1 probes hardware at 120 FPS and keeps HEVC available", async t => {
  const probes = [];
  installGlobals(t, { VideoDecoder: { isConfigSupported: async config => {
    probes.push(config);
    return { supported: true };
  }}});
  assert.deepEqual(await relayProfile("auto", true, target), {codec:"av1", hevc:true, rtcAV1:true});
  assert.deepEqual(probes.map(c => c.hardwareAcceleration), ["prefer-hardware", "prefer-hardware"]);
  assert.equal(probes[0].codedWidth, 1920);
  assert.equal(probes[0].codedHeight, 1080);
  assert.equal(probes[0].codec, "av01.0.12M.08");
  assert.deepEqual(await relayProfile("h265", true, target), {codec:"h265", hevc:true, rtcAV1:false});
  assert.deepEqual(await relayProfile("h264", true, target), {codec:"h264", hevc:false, rtcAV1:false});
  globalThis.VideoDecoder.isConfigSupported = async ({codec}) => ({supported: codec.startsWith("hvc1")});
  assert.deepEqual(await relayProfile("av1", false, target), {codec:"h265", hevc:true, rtcAV1:false});
});

test("browser smooth playback decisions are independent for WebRTC and WebCodecs", async t => {
  const original = Object.getOwnPropertyDescriptor(globalThis, "navigator");
  t.after(() => original ? Object.defineProperty(globalThis, "navigator", original) : delete globalThis.navigator);
  installGlobals(t, {VideoDecoder: {isConfigSupported: async () => ({supported:true})}});
  const calls = [];
  let slow = "webrtc";
  const decodingInfo = async options => {
    calls.push(options);
    return {supported:true, smooth:options.type !== slow, powerEfficient:true};
  };
  Object.defineProperty(globalThis, "navigator", {configurable:true, value:{mediaCapabilities:{decodingInfo}}});
  assert.deepEqual(await relayProfile("auto", true, target, 15000000), {codec:"av1", hevc:true, rtcAV1:false});
  assert.equal(calls[0].video.framerate, 120);
  assert.equal(calls[0].video.bitrate, 6000000);
  assert.equal(calls[1].video.bitrate, 15000000);
  slow = "file";
  assert.deepEqual(await relayProfile("auto", true, target), {codec:"h265", hevc:true, rtcAV1:true});
  assert.equal((await relayProfile("av1", false, target)).codec, "av1");
  globalThis.navigator.mediaCapabilities.decodingInfo = async () => ({supported:true,smooth:true,powerEfficient:false});
  assert.deepEqual(await relayProfile("auto", true, target), {codec:"h265", hevc:true, rtcAV1:false});
});

test("AV1 feedback separates network pressure and decoder overload across routes", () => {
  const session = new CodecSession();
  const relay = {}, rtc = {};
  const sample = {fps:120, codec:"AV1", videoKbps:10000, rttMs:10, rttFresh:true};
  const observe = (route, sample, now) => session.observe(route, sample, now, 12000);
  const slow = {...sample, rttMs:160};
  const backlog = {...sample, decodeBacklog:true};
  assert.equal(observe(relay, sample, 0), undefined);
  assert.equal(observe(relay, slow, 2000), undefined);
  assert.equal(observe(relay, {...slow, rttFresh:false}, 3000), undefined);
  assert.equal(observe(relay, slow, 4000), undefined);
  assert.equal(observe(relay, {...slow, fps:1}, 6000), undefined);
  for (let n = 8; n <= 12; n += 2) {
    assert.equal(observe(relay, {...slow, decodeBacklog:true}, n*1000), n === 12 ? "network" : undefined);
  }
  for (let n = 13; n <= 16; n++) assert.equal(observe(rtc, {...backlog, packetLoss:1.5}, n*1000), undefined);
  assert.equal(observe(relay, backlog, 17000), undefined);
  assert.equal(observe(relay, backlog, 18000), undefined);
  assert.equal(observe(rtc, backlog, 19000), undefined);
  assert.equal(observe(rtc, backlog, 23000), undefined);
  assert.equal(observe(rtc, backlog, 24000), undefined);
  assert.equal(observe(rtc, backlog, 25000), "decode");
});

test("packet counters cannot reset or replay independent ICE delay measurements", () => {
  const session = new CodecSession(), route = {};
  const poll = (at, fresh, rttMs = 120, packetLoss = 0) => session.observe(route, {
    codec: "H.265", fps: 120, videoKbps: 11000, rttMs, packetLoss, rttFresh: fresh,
  }, at, 12000);
  assert.equal(poll(0, true, 12), undefined);
  assert.equal(poll(1000, true), undefined);
  assert.equal(poll(2000, false), undefined);
  // A long gap invalidates the earlier delay sample.
  for (let sec = 5; sec < 9; sec++) assert.equal(poll(sec*1000, sec%2 === 1), undefined);
  assert.equal(poll(9000, true), "network");
  assert.equal(poll(10000, true, 12, 3), undefined);
  assert.equal(poll(11000, false, 12, 4), undefined);
  assert.equal(poll(12000, true, 12, 2), "network");
});

test("an overloaded AV1 operating point can recover at a lower FPS without oscillating", () => {
  const session = new CodecSession();
  session.relay = {codec:"av1", hevc:true, rtcAV1:true};
  session.setFrameRate(120);
  session.markOverloaded("encode");
  assert.equal(session.autoAV1(), false);
  assert.equal(session.autoAV1(true), false);
  assert.equal(session.fallbackNote("auto", true, "H.265"), "av1EncoderSlow");
  session.setFrameRate(60);
  assert.ok(session.autoAV1());
  session.setFrameRate(120);
  assert.equal(session.autoAV1(), false);
  session.setFrameRate(60);
  session.markOverloaded("decode");
  assert.equal(session.fallbackNote("auto", true, "H.265"), "av1DecoderSlow");
  session.setFrameRate(30);
  assert.ok(session.autoAV1());
  session.relayAV1Failed = true;
  assert.equal(session.autoAV1(), false);
  assert.equal(session.autoAV1(true), true);
});

test("low bitrate on a nearly idle stream does not trigger a codec change", () => {
  const session = new CodecSession(), route = {};
  for (let i = 0; i < 8; i++) {
    assert.equal(session.observe(route, {codec:"H.265",fps:30,videoKbps:420,
      rttMs:i ? 210 : 10, rttFresh:true, packetLoss:5}, i*1000, 12000), undefined);
  }
});

test("AV1 queue pressure requires sustained decoder buildup, not a network burst", t => {
  let now = 0;
  const events = [];
  installGlobals(t, {
    VideoDecoder: class {
      decodeQueueSize = 0;
      configure() { this.state = "configured"; }
      decode() { this.decodeQueueSize++; }
      close() { this.state = "closed"; }
    },
    EncodedVideoChunk: class {},
  });
  t.mock.method(performance, "now", () => now);
  const video = new RelayVideo({ getContext: type => type === "2d" ? {} : null }, e => events.push(e));
  const frame = key => video.push(new Uint8Array([1, key ? 5 : 4, 0, 0, 0, 0, 0x12, 0]));
  for (let i = 0; i <= WS_DECODE_BACKLOG; i++) frame(!i);
  assert.deepEqual(events, ["keyframe.req"]);
  now += WS_KEY_RETRY_MS;
  for (let i = 0; i <= WS_DECODE_BACKLOG; i++) { now += 8; frame(!i); }
  assert.deepEqual(events, ["keyframe.req", "av1.backlog", "keyframe.req"]);
  video.close();
});

test("automatic AV1 never inherits an AVC software decoder or retries with a CPU preference", t => {
  const attempts = [], events = [];
  installGlobals(t, {
    VideoDecoder: class {
      configure({codec, hardwareAcceleration}) {
        attempts.push([codec.split(".")[0], hardwareAcceleration]);
        if (hardwareAcceleration === "prefer-hardware") throw new DOMException("missing", "NotSupportedError");
        this.state = "configured";
      }
      decode() {}
      close() { this.state = "closed"; }
    },
    EncodedVideoChunk: class {},
  });
  const video = new RelayVideo({ getContext: type => type === "2d" ? {} : null }, e => events.push(e));
  const key = flags => new Uint8Array([1, flags, 0, 0, 0, 1, 0, 0, 1, 0x65]);
  video.push(key(1));
  video.push(key(5));
  assert.deepEqual(events, ["av1.failed", "keyframe.req"]);
  assert.deepEqual(attempts, [["avc1","prefer-hardware"], ["avc1","no-preference"], ["av01","prefer-hardware"]]);
  video.close();
});

test("new decoder probes cannot undo a confirmed fallback in the same stream", () => {
  const session = new CodecSession();
  session.relay = {codec:"av1", hevc:true};
  const selected = (eligible, chroma = false) => session.relayFields("auto", chroma, eligible).codec;
  assert.equal(selected(true), "av1");
  assert.equal(selected(false), "h265");
  assert.equal(selected(true, true), "h264");
  session.rtcAV1Failed = true;
  assert.equal(selected(true), "av1", "a failed direct probe must not change relay media");
  session.hostAV1Failed = true;
  assert.equal(selected(true), "h265");
  assert.equal(session.fallbackNote("auto", true, "H.265"), "av1HostFallback");
  session.relayHEVCFailed = true;
  session.relay = {codec:"av1", hevc:true};
  assert.equal(selected(true), "h264");
  assert.equal(session.fallbackNote("auto", true, "H.264"), "hevcRelayUnsupported");
});
