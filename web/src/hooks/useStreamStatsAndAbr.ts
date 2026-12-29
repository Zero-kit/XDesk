import { CompositorCounter, rtcFrameRates, type PresentationSource } from "../lib/frameRates";
import { rtcTiming } from "../lib/rtcTiming";
import { icePath } from "../lib/routeTelemetry";
import type { WSRelayPlayer } from "../lib/wsRelayPlayer";
import { MutableRefObject, useEffect, useRef } from "react";
import { ControllerPreferences } from "../lib/prefs";
import { receivedMediaDelta } from "../lib/mediaUsage";
import { VideoWatch } from "../lib/videoWatch";

export interface StreamStats {
  jitterMs?: number;
  decodeMs?: number;
  freezes?: number;
  frozenSeconds?: number;
  rttMs: number | null;
  // Only presented frames feed the HUD headline and trend.
  fps: number | null;
  presentationSource?: PresentationSource;
  receivedFps?: number | null;
  decodedFps?: number | null;
  videoKbps: number | null;
  audioKbps?: number | null;
  packetLoss?: number | null;
  decodeBacklog?: boolean;
  decodeP50Ms?: number | null;
  decodeP95Ms?: number | null;
  direct?: boolean;
  rttFresh?: boolean;
  codec: string;
  routeType?: "lan" | "p2p" | "turn" | "ws" | "";
  remoteIP?: string;
}

interface UseStreamStatsAndAbrOptions {
  connState: "connecting" | "connected" | "error";
  abrEnabled: boolean;
  fixedProfile: boolean;
  wsRelayRef: MutableRefObject<WSRelayPlayer | null>;
  checkDirectDelay: (pc: RTCPeerConnection, ms: number) => void;
  videoRef: MutableRefObject<HTMLVideoElement | null>;
  pcRef: MutableRefObject<RTCPeerConnection | null>;
  mediaBytesRef: MutableRefObject<number>;
  watchRef: MutableRefObject<VideoWatch>;
  presented: () => void;
  onSample: (sample: StreamStats) => void;
  showMetricsRef: MutableRefObject<boolean>;
  requestedQualityRef: MutableRefObject<ControllerPreferences["quality"]>;
  requestedFpsRef: MutableRefObject<ControllerPreferences["fpsCap"]>;
  sendCtrl: (jsonText: string) => boolean;
  sendStreamPrefs: (
    quality?: ControllerPreferences["quality"],
    fpsCap?: ControllerPreferences["fpsCap"],
  ) => boolean;
}

function formatCodec(mime?: string): string {
  if (!mime) return "";
  const lower = mime.toLowerCase();
  if (lower.includes("h264")) return "H.264";
  if (lower.includes("h265") || lower.includes("hevc")) return "H.265";
  if (lower.includes("av1")) return "AV1";
  if (lower.includes("vp9")) return "VP9";
  if (lower.includes("vp8")) return "VP8";
  return mime.replace(/^video\//i, "").toUpperCase();
}

export function useStreamStatsAndAbr({
  connState,
  abrEnabled,
  fixedProfile,
  wsRelayRef,
  checkDirectDelay,
  pcRef,
  videoRef,
  mediaBytesRef,
  watchRef,
  presented,
  onSample,
  showMetricsRef,
  requestedQualityRef,
  requestedFpsRef,
  sendCtrl,
  sendStreamPrefs,
}: UseStreamStatsAndAbrOptions) {
  // Report feedback as soon as getStats resolves. A second 1 Hz timer can
  // otherwise transmit the previous poll, adding a full second of lag.
  const feedback = useRef(false);
  feedback.current = connState === "connected" && abrEnabled && !fixedProfile;
  const sampleRef = useRef(onSample);
  sampleRef.current = onSample;
  // Sample independently of the overlay. StreamPage also uses these readings
  // for audio activity and upload throttling.
  useEffect(() => {
    const sendFeedback = (rtt: number | null | undefined, loss?: number | null, dropped = 0) => {
      if (!feedback.current || document.hidden || (rtt == null && loss == null && !dropped)) return;
      sendCtrl(JSON.stringify({
        type: "abr.telemetry",
        rtt_ms: rtt ?? -1,
        loss_pct: loss ?? undefined,
        dropped_delta: dropped,
      }));
    };
    let lastIceSample: string | undefined;
    let lastPC: RTCPeerConnection | null = null;
    let lastBytes: number | undefined;
    let lastFrames: number | undefined;
    let previousPresented: number | undefined;
    const compositor = new CompositorCounter();
    let lastDropped: number | undefined;
    let previousVideo: RTCInboundRtpStreamStats | undefined;
    let audioPrev: { bytes: number; ts: number } | undefined;
    let packetsPrev: { lost: number; received: number } | undefined;
    let lastTs = performance.now();

    let poll = 0;
    let lastReportAt = 0;
    let baseline = true;
    const clearReadings = () => {
      compositor.clear();
      previousPresented = undefined;
      if (lastPC && pcRef.current && !baseline) {
        sampleRef.current({ fps: null, videoKbps: null, rttMs: null, codec: "" });
      }
      // A background pause breaks the rate window, not the identity of
      // cumulative packet/frame counters or the last ICE response.
      if (lastPC !== pcRef.current) {
        lastPC = null;
        lastIceSample = undefined;
        lastBytes = lastFrames = undefined;
      }
      baseline = true;
    };
    const onVisibility = () => {
      ++poll;
      clearReadings();
    };
    document.addEventListener("visibilitychange", onVisibility);
    const timer = window.setInterval(async () => {
      const id = ++poll;
      const pc = pcRef.current;
      if (document.hidden) {
        if (lastPC) clearReadings();
        return;
      }
      if (!pc || pc.connectionState !== "connected") {
        if (!pc && feedback.current) sendFeedback(wsRelayRef.current?.delay?.take(performance.now()));
        clearReadings();
        return;
      }
      if (lastPC && (lastPC !== pc || performance.now() - lastReportAt > 3000)) clearReadings();
      const report = await pc.getStats().catch(() => null);
      if (pc !== pcRef.current || id !== poll || document.hidden || pc.connectionState !== "connected") return;
      if (!report) { clearReadings(); return; }
      mediaBytesRef.current += receivedMediaDelta(pc, report);
      lastReportAt = performance.now();
      const first = baseline || lastPC !== pc;
      if (first) {
        audioPrev = undefined;
        packetsPrev = undefined;
        lastDropped = previousVideo = undefined;
        lastPC = pc;
        baseline = false;
      }
      let droppedDelta = 0;
      const showMetrics = showMetricsRef.current;
      // Each poll is a snapshot. Never carry a previous sample into a missing field.
      const patch: StreamStats = { fps: null, videoKbps: null, rttMs: null, packetLoss: null, audioKbps: null, codec: "" };
      report.forEach((stat) => {
        if (stat.type === "inbound-rtp" && stat.kind === "audio" && typeof stat.bytesReceived === "number") {
          const ts = performance.now();
          const bytes = stat.bytesReceived;
          const audioKbps =
            audioPrev && ts > audioPrev.ts && bytes >= audioPrev.bytes
              ? ((bytes - audioPrev.bytes) * 8) / (ts - audioPrev.ts)
              : null;
          audioPrev = { bytes, ts };
          patch.audioKbps = audioKbps;
        } else if (stat.type === "inbound-rtp" && stat.kind === "video") {
          if (previousVideo && (previousVideo.id !== stat.id || previousVideo.ssrc !== stat.ssrc)) {
            lastBytes = lastFrames = lastDropped = packetsPrev = previousPresented = undefined;
            compositor.clear();
          }
          Object.assign(patch, rtcTiming(stat, previousVideo));
          let packetLoss: number | null = null;
          if (typeof stat.packetsLost === "number" && typeof stat.packetsReceived === "number") {
            const lost = stat.packetsLost;
            const received = stat.packetsReceived;
            if (packetsPrev && received >= packetsPrev.received) {
              const missing = Math.max(0, lost - packetsPrev.lost);
              const total = received - packetsPrev.received + missing;
              if (total > 0) packetLoss = (missing * 100) / total;
            }
            packetsPrev = { lost, received };
          }
          const now = performance.now();
          const dt = Math.max(0.1, (now - lastTs) / 1000);
          const bytes = stat.bytesReceived as number | undefined;
          const videoKbps =
            !first && bytes !== undefined && lastBytes !== undefined && bytes >= lastBytes
              ? ((bytes - lastBytes) * 8) / dt / 1000
              : null;
          const frames = stat.framesDecoded as number | undefined;
          const watch = watchRef.current;
          const ready = !watch.awaitingFirstFrame;
          const callbackFrames = ready && stat.framesRendered == null
            ? compositor.read(videoRef.current) : undefined;
          const rates = rtcFrameRates(stat, previousVideo, dt, callbackFrames, previousPresented);
          Object.assign(patch, rates);
          if (bytes !== undefined && bytes > (lastBytes ?? 0)) {
            watchRef.current.packet(performance.now());
          }
          // The watchdog can use decoder progress on older engines that expose
          // neither presentation counter. It never supplies the HUD's FPS.
          const advanced = rates.presentationSource === "rendered" ? stat.framesRendered > (previousVideo?.framesRendered ?? 0)
            : callbackFrames !== undefined ? callbackFrames > (previousPresented ?? 0)
            : frames !== undefined && frames > (lastFrames ?? 0);
          if (ready && advanced) presented();
          previousPresented = callbackFrames;
          if (typeof stat.framesDropped === "number") {
            const dropped = Math.max(0, stat.framesDropped - (lastDropped ?? stat.framesDropped));
            droppedDelta += dropped;
            if (lastFrames !== undefined && frames !== undefined && frames > lastFrames &&
                patch.decodeMs !== undefined) {
              const count = frames - lastFrames;
              // Require both sustained decoder work and actual misses.
              patch.decodeBacklog = dt <= 2 && count + dropped >= 12 && dropped >= count * 0.15 &&
                patch.decodeMs * (count + dropped) > dt * 1000;
            }
            lastDropped = stat.framesDropped;
          }
          previousVideo = stat;
          lastFrames = frames;
          lastBytes = bytes;
          lastTs = now;
          patch.videoKbps = videoKbps;
          patch.packetLoss = packetLoss;
          if (typeof stat.codecId === "string") {
            patch.codec = formatCodec(report.get(stat.codecId)?.mimeType);
          }
        }
      });
      if (patch.receivedFps === undefined) {
        previousVideo = undefined;
        previousPresented = lastFrames = lastBytes = lastDropped = packetsPrev = undefined;
        compositor.clear();
      }
      const path = icePath(report);
      const fresh = !!path && path.sample !== lastIceSample;
      if (path) {
        patch.rttMs = path.rttMs;
        patch.rttFresh = fresh;
        patch.direct = path.direct;
        if (showMetrics) {
          patch.routeType = path.route;
          patch.remoteIP = path.remoteIP;
        }
        lastIceSample = path.sample;
        if (fresh && path.direct && path.rttMs !== null) {
          checkDirectDelay(pc, path.rttMs);
          if (pc !== pcRef.current) { clearReadings(); return; }
        }
      }
      sendFeedback(fresh ? patch.rttMs : null, patch.packetLoss, droppedDelta);
      sampleRef.current(patch);
    }, 1000);
    return () => {
      ++poll;
      compositor.clear();
      document.removeEventListener("visibilitychange", onVisibility);
      clearInterval(timer);
    };
  }, []);

  useEffect(() => {
    if (connState !== "connected" || fixedProfile || abrEnabled) return;
    sendStreamPrefs(requestedQualityRef.current, requestedFpsRef.current);
  }, [connState, abrEnabled, fixedProfile]);
}
