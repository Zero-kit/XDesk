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
    prefs.chroma === "420" && prefs.transportMode !== "turn";
}

// RTC has its own decoder stack. The SDP is authoritative even if
// setCodecPreferences is missing, ignored or rejected by a WebView.
export function offerCodec(pref: Preference, sdp: string) {
  if (pref === "av1" && /^a=rtpmap:\d+ AV1\/90000\s*$/im.test(sdp)) return "av1";
  if (pref !== "h264" && pref !== "av1" && /^a=rtpmap:\d+ H265\/90000\s*$/im.test(sdp)) return "h265";
  return "h264";
}

export const av1Main = "av01.0.08M.08";

// An explicitly selected AV1 stream may use the platform default decoder.
// Automatic HEVC is enabled only when hardware decoding can be requested.
export async function relayCodec(pref: Preference) {
  if (pref === "h264" || typeof VideoDecoder === "undefined" || !VideoDecoder.isConfigSupported) return "h264";
  const av1 = pref === "av1";
  try {
    const config = await VideoDecoder.isConfigSupported({
      codec: av1 ? av1Main : "hvc1.1.6.L120.B0",
      optimizeForLatency: true,
      hardwareAcceleration: av1 ? "no-preference" : "prefer-hardware",
    });
    if (config.supported) return av1 ? "av1" : "h265";
  } catch { /* Keep the baseline codec if the capability probe fails. */ }
  return "h264";
}
