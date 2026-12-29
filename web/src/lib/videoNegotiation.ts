import { av1ProbeCodec, type DecodeTarget } from "./av1.ts";
import type { ControllerPreferences } from "./prefs";

// A background upgrade can only replace a working WS connection with a
// direct candidate. Keep STUN, without allocating TURN or copying credentials.
export function directIceServers(servers: RTCIceServer[]): RTCIceServer[] {
  return servers.flatMap(({ urls }) => {
    const stun = (typeof urls === "string" ? [urls] : urls)
      .map(url => url.trim().split("?", 1)[0])
      .filter(url => /^stuns?:[^/\s]+$/i.test(url));
    return stun.length ? [{ urls: stun }] : [];
  });
}

type Preference = ControllerPreferences["codec"];

export function hdrCompatible(prefs: Pick<ControllerPreferences, "codec" | "chroma" | "transportMode">) {
  return (prefs.codec === "auto" || prefs.codec === "h265") &&
    prefs.chroma === "420" && (prefs.transportMode === "auto" || prefs.transportMode === "ws-relay");
}

// Fixed-profile shares skip this step to retain every available decoder.
export function preferRtcCodec(video: RTCRtpTransceiver, preference: Preference) {
  if (typeof RTCRtpReceiver === "undefined" || !RTCRtpReceiver.getCapabilities || !video.setCodecPreferences) return;
  try {
    const caps = RTCRtpReceiver.getCapabilities("video")?.codecs ?? [];
    const av1 = caps.filter(c => c.mimeType.toLowerCase() === "video/av1");
    if (preference === "av1" && av1.length > 0) {
      video.setCodecPreferences([...av1, ...caps.filter(c => !av1.includes(c))]);
      return;
    }
    const hevc = caps.filter(c => c.mimeType.toLowerCase() === "video/h265");
    const h264 = caps.filter(c => c.mimeType.toLowerCase() === "video/h264");
    const rest = caps.filter(c => !h264.includes(c) && !hevc.includes(c));
    if (preference === "h264" && h264.length > 0) {
      video.setCodecPreferences([...h264, ...rest]);
    } else if (preference !== "h264" && hevc.length > 0) {
      video.setCodecPreferences([...hevc, ...h264, ...rest]);
    }
  } catch { /* The browser may reject a custom capability order. */ }
}

// RTC has its own decoder stack. The SDP is authoritative even if
// setCodecPreferences is missing, ignored or rejected by a WebView.
export function offerCodec(pref: Preference, sdp: string) {
  if (pref === "av1" && /^a=rtpmap:\d+ AV1\/90000\s*$/im.test(sdp)) return "av1";
  if (pref !== "h264" && /^a=rtpmap:\d+ H265\/90000\s*$/im.test(sdp)) return "h265";
  return "h264";
}

export function autoAV1Candidate(os: string, quality: string, limit: number, constrained = false) {
  return /^(windows|linux)\b/i.test(os.trim()) &&
    (quality === "balanced" || quality === "eco" || limit > 0 || constrained);
}

export function decodeTarget(resolution: string | undefined, refresh: number | undefined,
  fpsCap: number, kbps: number): DecodeTarget {
  const match = /^(\d{2,5})[x×](\d{2,5})$/i.exec(resolution?.trim() ?? "");
  return {
    width: Number(match?.[1]) || 1920,
    height: Number(match?.[2]) || 1080,
    framerate: refresh && refresh > 1 ? Math.min(fpsCap, refresh) : fpsCap,
    bitrate: kbps * 1000,
  };
}

async function supportsRelayCodec(codec: string, target: DecodeTarget, allowSoftware = false) {
  if (typeof VideoDecoder === "undefined" || !VideoDecoder.isConfigSupported) return false;
  try {
    const config = await VideoDecoder.isConfigSupported({
      codec, codedWidth: target.width, codedHeight: target.height,
      optimizeForLatency: true,
      hardwareAcceleration: allowSoftware ? "no-preference" : "prefer-hardware",
    });
    return !!config.supported;
  } catch { return false; }
}

// Query the browser's two independent decoding paths. A missing API (or an
// unrecognized container) leaves the hardware-config probe as the fallback.
async function smoothAV1(target: DecodeTarget, codec: string, rtc: boolean): Promise<boolean | undefined> {
  if (typeof navigator === "undefined" || !navigator.mediaCapabilities?.decodingInfo) return;
  try {
    const info = await navigator.mediaCapabilities.decodingInfo({
      type: rtc ? "webrtc" : "file",
      video: { ...target, contentType: rtc ? "video/AV1" : `video/mp4; codecs="${codec}"` },
    });
    if (info.supported) return info.smooth && info.powerEfficient;
    if (rtc) return false;
  } catch { /* Some WebViews lack WebRTC capability queries. */ }
}

export interface RelayProfile {
  codec: Exclude<Preference, "auto">;
  hevc: boolean;
  rtcAV1: boolean;
}

export async function relayProfile(pref: Preference, autoAV1: boolean, target: DecodeTarget,
  rtcBitrate = target.bitrate): Promise<RelayProfile> {
  const codec = av1ProbeCodec(target);
  const probe = pref === "auto" && autoAV1 && !!codec;
  const [hardware, hevc, smooth, rtc] = await Promise.all([
    (pref === "av1" || probe) && supportsRelayCodec(codec ?? "av01.0.08M.08", target, pref === "av1"),
    pref !== "h264" && supportsRelayCodec("hvc1.1.6.L120.B0", target),
    probe && smoothAV1(target, codec!, false),
    probe && smoothAV1({ ...target, bitrate: rtcBitrate }, codec!, true),
  ]);
  const av1 = hardware && (pref === "av1" || smooth !== false);
  return { codec: av1 ? "av1" : hevc ? "h265" : "h264", hevc, rtcAV1: rtc ?? av1 };
}

interface VideoSample {
  codec: string;
  fps: number | null;
  receivedFps?: number | null;
  decodedFps?: number | null;
  videoKbps: number | null;
  rttMs: number | null;
  rttFresh?: boolean;
  packetLoss?: number | null;
  decodeBacklog?: boolean;
}

// Count fresh observations only. Never treat idle desktop FPS, render vs
// display refresh mismatch or an isolated burst of late packets as overload.
class CodecLoad {
  private lastRTT = -Infinity;
  private queued = 0;
  private lastLoss = -Infinity;
  private losses = 0;
  private lastBacklog = -Infinity;
  private backlog = 0;
  private bestRTT = Infinity;

  observe(sample: VideoSample, now: number, targetKbps: number) {
    const rtt = sample.rttFresh ? sample.rttMs : null;
    const loss = sample.packetLoss ?? 0;
    if (rtt !== null) this.bestRTT = Math.min(this.bestRTT, rtt);
    const queued = rtt !== null && rtt >= this.bestRTT + Math.max(45, this.bestRTT / 2);
    // ICE RTT can refresh less frequently than RTP packet counters.
    // A loss-free second cannot confirm or dismiss the last queue sample.
    if (now - this.lastRTT > 3200) this.queued = 0;
    if (now - this.lastLoss > 3200) this.losses = 0;
    if ((sample.receivedFps ?? sample.decodedFps ?? sample.fps ?? 0) < 10 || (sample.videoKbps ?? 0) < targetKbps * 0.5) {
      this.queued = this.losses = 0;
    } else {
      if (rtt !== null) {
        this.lastRTT = now;
        this.queued = queued ? this.queued + 1 : 0;
      }
      if (sample.packetLoss != null) {
        this.lastLoss = now;
        this.losses = loss >= 2 ? this.losses + 1 : 0;
      }
    }
    if (now - this.lastBacklog > 2500) this.backlog = 0;
    this.lastBacklog = now;
    this.backlog = sample.codec === "AV1" && sample.decodeBacklog && !queued && this.queued === 0 && loss < 1
      ? this.backlog + 1 : 0;
    if (this.backlog >= 3) return "decode";
    if (this.queued >= 3 || this.losses >= 3) return "network";
  }
}

// Local decoder probes are hints. Remember confirmed failures separately so
// refreshing capabilities after a settings change cannot undo a fallback.
export class CodecSession {
  relay: RelayProfile = { codec: "h264", hevc: false, rtcAV1: false };
  constrained = false;
  private failedLoad?: { reason: "encode" | "decode"; maxFPS: number };
  private fps = 120;
  private load = new CodecLoad();
  private route?: object;
  hostAV1Failed = false;
  rtcAV1Failed = false;
  relayAV1Failed = false;
  relayHEVCFailed = false;

  get overload() {
    return this.failedLoad && this.fps > this.failedLoad.maxFPS ? this.failedLoad.reason : undefined;
  }

  // Keep a failed operating point blocked if the viewer steps down and
  // later returns to the same FPS. Changing the cap never erases errors.
  setFrameRate(fps: number) {
    if (this.fps !== fps) this.route = undefined;
    this.fps = fps;
  }

  markOverloaded(reason: "encode" | "decode") {
    if (!this.overload) this.failedLoad = { reason, maxFPS: Math.floor(this.fps * 0.75) };
  }

  observe(route: object, sample: VideoSample, now: number, targetKbps: number) {
    if (this.route !== route) {
      this.route = route;
      this.load = new CodecLoad();
    }
    return this.load.observe(sample, now, targetKbps);
  }

  autoAV1(rtc = false) {
    if (this.hostAV1Failed || this.overload) return false;
    return rtc ? this.relay.rtcAV1 && !this.rtcAV1Failed : this.relay.codec === "av1" && !this.relayAV1Failed;
  }

  relayFields(pref: Preference, chroma444: boolean, eligible: boolean) {
    const hevc = !chroma444 && !this.relayHEVCFailed && this.relay.hevc;
    const av1 = !chroma444 && this.autoAV1() && (pref === "av1" || (pref === "auto" && eligible));
    return { ws_hevc: hevc, codec: av1 ? "av1" : hevc ? "h265" : "h264", auto_av1: av1 && pref === "auto" };
  }

  fallbackNote(pref: Preference, relay: boolean, codec: string) {
    if (!codec || codec === "AV1") return;
    if (relay && this.relayHEVCFailed && codec === "H.264") return "hevcRelayUnsupported";
    if (this.overload && pref === "auto") return this.overload === "encode" ? "av1EncoderSlow" : "av1DecoderSlow";
    if (this.hostAV1Failed || (!relay && this.rtcAV1Failed)) return "av1HostFallback";
    if (relay && (this.relayAV1Failed || (pref === "av1" && this.relay.codec !== "av1"))) return "av1RelayUnsupported";
  }
}
