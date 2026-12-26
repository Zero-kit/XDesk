import { MutableRefObject, useEffect, useRef } from "react";
import { ControllerPreferences } from "../lib/prefs";
import { receivedMediaDelta } from "../lib/mediaUsage";
import { VideoWatch } from "../lib/videoWatch";

export interface StreamStats {
  rttMs: number | null;
  fps: number | null;
  videoKbps: number | null;
  audioKbps?: number | null;
  packetLoss?: number | null;
  codec: string;
  routeType?: "lan" | "p2p" | "turn" | "ws" | "";
  remoteIP?: string;
}

export interface AbrState {
  badStreak: number;
  goodStreak: number;
  lastSwitchAt: number;
  activeQuality: ControllerPreferences["quality"];
}

interface UseStreamStatsAndAbrOptions {
  connState: "connecting" | "connected" | "error";
  abrEnabled: boolean;
  fixedProfile: boolean;
  showMetricsRef: MutableRefObject<boolean>;
  externalRttRef?: MutableRefObject<number | null>;
  pcRef: MutableRefObject<RTCPeerConnection | null>;
  mediaBytesRef: MutableRefObject<number>;
  watchRef: MutableRefObject<VideoWatch>;
  presented: () => void;
  setStats: (sample: StreamStats) => void;
  userCeilingQualityRef: MutableRefObject<ControllerPreferences["quality"]>;
  abrStateRef: MutableRefObject<AbrState>;
  requestedQualityRef: MutableRefObject<ControllerPreferences["quality"]>;
  requestedFpsRef: MutableRefObject<ControllerPreferences["fpsCap"]>;
  sendCtrl: (jsonText: string) => boolean;
  sendStreamPrefs: (
    quality?: ControllerPreferences["quality"],
    fpsCap?: ControllerPreferences["fpsCap"],
  ) => boolean;
  showToast: (msg: string, durationMs?: number) => void;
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
  showMetricsRef,
  externalRttRef,
  pcRef,
  mediaBytesRef,
  watchRef,
  presented,
  setStats,
  userCeilingQualityRef,
  abrStateRef,
  requestedQualityRef,
  requestedFpsRef,
  sendCtrl,
  sendStreamPrefs,
}: UseStreamStatsAndAbrOptions) {
  const latestStatsRef = useRef<{ rttMs: number | null; packetLoss?: number | null }>({
    rttMs: null,
    packetLoss: null,
  });
  const droppedRef = useRef(0);
  const hadAudioRef = useRef(false);

  // Poll WebRTC stats every second. Only push React state updates when the metrics overlay
  // is visible (or when audio activity first appears) so StreamPage avoids 1Hz full-tree re-renders.
  useEffect(() => {
    let lastPC: RTCPeerConnection | null = null;
    let lastBytes: number | undefined;
    let lastFrames: number | undefined;
    let lastDropped: number | undefined;
    let audioPrev: { bytes: number; ts: number } | undefined;
    let packetsPrev: { lost: number; received: number } | undefined;
    let lastTs = performance.now();

    let poll = 0;
    let lastReportAt = 0;
    const clearReadings = () => {
      latestStatsRef.current = { rttMs: null, packetLoss: null };
      if (lastPC && (showMetricsRef.current || hadAudioRef.current)) {
        setStats({ fps: null, videoKbps: null, rttMs: null, codec: "" });
      }
      lastPC = null;
      droppedRef.current = 0;
      hadAudioRef.current = false;
    };
    const timer = window.setInterval(async () => {
      const id = ++poll;
      const pc = pcRef.current;
      if (!pc || pc.connectionState !== "connected") {
        clearReadings();
        return;
      }
      if (lastPC && (lastPC !== pc || performance.now() - lastReportAt > 3000)) clearReadings();
      const report = await pc.getStats().catch(() => null);
      if (pc !== pcRef.current || id !== poll) return;
      if (report) mediaBytesRef.current += receivedMediaDelta(pc, report);
      lastReportAt = performance.now();
      if (lastPC !== pc) {
        audioPrev = undefined;
        packetsPrev = undefined;
        lastFrames = undefined;
        lastDropped = undefined;
        lastBytes = undefined;
        hadAudioRef.current = false;
        lastPC = pc;
      }
      const codecById = new Map<string, string>();
      const localCands = new Map<string, { type?: string }>();
      const remoteCands = new Map<string, { type?: string; address?: string; ip?: string }>();
      report?.forEach((stat) => {
        if (stat.type === "codec" && stat.id && typeof stat.mimeType === "string") {
          const label = formatCodec(stat.mimeType);
          if (label) codecById.set(stat.id, label);
        } else if (stat.type === "local-candidate" && stat.id) {
          localCands.set(stat.id, { type: stat.candidateType });
        } else if (stat.type === "remote-candidate" && stat.id) {
          remoteCands.set(stat.id, {
            type: stat.candidateType,
            address: stat.address,
            ip: stat.ip,
          });
        }
      });
      // Each poll is a snapshot. Never carry a previous sample into a missing field.
      const patch: StreamStats = { fps: null, videoKbps: null, rttMs: null, packetLoss: null, audioKbps: null, codec: "" };
      report?.forEach((stat) => {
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
            bytes !== undefined && lastBytes !== undefined && bytes >= lastBytes
              ? ((bytes - lastBytes) * 8) / dt / 1000
              : null;
          const frames = stat.framesDecoded as number | undefined;
          const fps =
            frames !== undefined && lastFrames !== undefined && frames >= lastFrames
              ? Math.round((frames - lastFrames) / dt)
              : (stat.framesPerSecond ?? null);
          if (bytes !== undefined && bytes > (lastBytes ?? 0)) {
            watchRef.current.packet(performance.now());
          }
          if (frames !== undefined && frames > (lastFrames ?? 0)) presented();
          if (typeof stat.framesDropped === "number") {
            droppedRef.current += Math.max(0, stat.framesDropped - (lastDropped ?? stat.framesDropped));
            lastDropped = stat.framesDropped;
          }
          lastFrames = frames;
          lastBytes = bytes;
          lastTs = now;
          const codecLabel = typeof stat.codecId === "string" ? codecById.get(stat.codecId) || "" : "";
          patch.fps = fps;
          patch.videoKbps = videoKbps;
          patch.packetLoss = packetLoss;
          if (codecLabel) patch.codec = codecLabel;
        } else if (stat.type === "candidate-pair" && stat.nominated) {
          const lc =
            typeof stat.localCandidateId === "string" ? localCands.get(stat.localCandidateId) : undefined;
          const rc =
            typeof stat.remoteCandidateId === "string" ? remoteCands.get(stat.remoteCandidateId) : undefined;
          let routeType: "lan" | "p2p" | "turn" | "" = "";
          if (lc?.type === "relay" || rc?.type === "relay") {
            routeType = "turn";
          } else if (lc?.type === "host" && rc?.type === "host") {
            routeType = "lan";
          } else if (rc?.type || lc?.type) {
            routeType = "p2p";
          }
          const remoteIP = rc?.address || rc?.ip || "";
          if (typeof stat.currentRoundTripTime === "number") {
            patch.rttMs = Math.round(stat.currentRoundTripTime * 1000);
          }
          if (routeType) patch.routeType = routeType;
          if (remoteIP) patch.remoteIP = remoteIP;
        }
      });
      latestStatsRef.current = { rttMs: patch.rttMs, packetLoss: patch.packetLoss };
      const hasAudioNow = Boolean(patch.audioKbps && patch.audioKbps > 0);
      const audioFlipped = hasAudioNow !== hadAudioRef.current;
      hadAudioRef.current = hasAudioNow;
      if (showMetricsRef.current || audioFlipped) setStats(patch);
    }, 1000);
    return () => {
      ++poll;
      clearInterval(timer);
    };
  }, []);

  // Single-loop ABR: forward 1Hz network telemetry to the Host ABR controller instead of
  // switching discrete quality tiers on the client (which causes encoder restarts).
  useEffect(() => {
    droppedRef.current = 0;
    if (connState !== "connected" || fixedProfile) return;
    if (!abrEnabled) {
      const ceiling = userCeilingQualityRef.current;
      abrStateRef.current = {
        badStreak: 0,
        goodStreak: 0,
        lastSwitchAt: Date.now(),
        activeQuality: ceiling,
      };
      requestedQualityRef.current = ceiling;
      sendStreamPrefs(ceiling, requestedFpsRef.current);
      return;
    }
    const timer = window.setInterval(() => {
      const rttMs = pcRef.current ? latestStatsRef.current.rttMs : externalRttRef?.current ?? null;
      const packetLoss = pcRef.current ? latestStatsRef.current.packetLoss : null;
      const dropped = pcRef.current ? droppedRef.current : 0;
      droppedRef.current = 0;
      if (rttMs == null && packetLoss == null && !dropped) return;
      sendCtrl(
        JSON.stringify({
          type: "abr.telemetry",
          rtt_ms: rttMs ?? -1,
          loss_pct: packetLoss ?? undefined,
          dropped_delta: dropped,
        }),
      );
    }, 1000);
    return () => clearInterval(timer);
  }, [connState, abrEnabled, fixedProfile]);
}
