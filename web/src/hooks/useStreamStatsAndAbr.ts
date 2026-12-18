import { Dispatch, MutableRefObject, SetStateAction, useEffect, useRef } from "react";
import { ControllerPreferences } from "../lib/prefs";
import { ABR_THRESHOLDS } from "../lib/streamPresets";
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
  pcRef: MutableRefObject<RTCPeerConnection | null>;
  mediaBytesRef: MutableRefObject<number>;
  watchRef: MutableRefObject<VideoWatch>;
  presented: () => void;
  stats: StreamStats;
  setStats: Dispatch<SetStateAction<StreamStats>>;
  userCeilingQualityRef: MutableRefObject<ControllerPreferences["quality"]>;
  abrStateRef: MutableRefObject<AbrState>;
  requestedQualityRef: MutableRefObject<ControllerPreferences["quality"]>;
  requestedFpsRef: MutableRefObject<ControllerPreferences["fpsCap"]>;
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
  pcRef,
  mediaBytesRef,
  watchRef,
  presented,
  stats,
  setStats,
  userCeilingQualityRef,
  abrStateRef,
  requestedQualityRef,
  requestedFpsRef,
  sendStreamPrefs,
  showToast,
}: UseStreamStatsAndAbrOptions) {
  const latestStatsRef = useRef<{ rttMs: number | null; packetLoss?: number | null }>({
    rttMs: null,
    packetLoss: null,
  });

  // Poll WebRTC stats every second
  useEffect(() => {
    let lastPC: RTCPeerConnection | null = null;
    let lastBytes: number | undefined;
    let lastFrames: number | undefined;
    let audioPrev: { bytes: number; ts: number } | undefined;
    let packetsPrev: { lost: number; received: number } | undefined;
    let lastTs = performance.now();

    const timer = window.setInterval(async () => {
      const pc = pcRef.current;
      if (!pc || pc.connectionState !== "connected") return;
      const report = await pc.getStats().catch(() => null);
      if (!report) return;
      if (pc !== pcRef.current) return;
      if (lastPC !== pc) {
        audioPrev = undefined;
        packetsPrev = undefined;
        lastFrames = undefined;
        lastBytes = undefined;
        lastPC = pc;
      }
      const codecById = new Map<string, string>();
      const localCands = new Map<string, { type?: string }>();
      const remoteCands = new Map<string, { type?: string; address?: string; ip?: string }>();
      report.forEach((stat) => {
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
      report.forEach((stat) => {
        if (stat.type === "inbound-rtp" && stat.kind === "audio" && typeof stat.bytesReceived === "number") {
          const ts = performance.now();
          const bytes = stat.bytesReceived;
          const audioKbps =
            audioPrev && ts > audioPrev.ts && bytes >= audioPrev.bytes
              ? ((bytes - audioPrev.bytes) * 8) / (ts - audioPrev.ts)
              : null;
          mediaBytesRef.current += Math.max(0, bytes - (audioPrev?.bytes ?? 0));
          audioPrev = { bytes, ts };
          setStats((prev) => ({ ...prev, audioKbps }));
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
            mediaBytesRef.current += bytes - (lastBytes ?? 0);
            watchRef.current.packet(performance.now());
          }
          if (frames !== undefined && frames > (lastFrames ?? 0)) presented();
          lastFrames = frames;
          lastBytes = bytes;
          lastTs = now;
          const codecLabel = typeof stat.codecId === "string" ? codecById.get(stat.codecId) || "" : "";
          setStats((prev) => ({
            ...prev,
            fps,
            videoKbps,
            packetLoss,
            codec: codecLabel || prev.codec,
          }));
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
          setStats((prev) => ({
            ...prev,
            rttMs:
              typeof stat.currentRoundTripTime === "number"
                ? Math.round(stat.currentRoundTripTime * 1000)
                : prev.rttMs,
            routeType: routeType || prev.routeType,
            remoteIP: remoteIP || prev.remoteIP,
          }));
        }
      });
    }, 1000);
    return () => clearInterval(timer);
  }, []);

  // Keep latest network stats accessible to the ABR loop without resetting its timer
  useEffect(() => {
    latestStatsRef.current = { rttMs: stats.rttMs, packetLoss: stats.packetLoss };
  }, [stats.rttMs, stats.packetLoss]);

  // Adaptive Bitrate (ABR): step down under sustained packet loss or high RTT, recover up to user ceiling
  useEffect(() => {
    if (connState !== "connected") return;
    if (!abrEnabled) {
      const ceiling = userCeilingQualityRef.current;
      if (abrStateRef.current.activeQuality !== ceiling || requestedQualityRef.current !== ceiling) {
        abrStateRef.current = {
          badStreak: 0,
          goodStreak: 0,
          lastSwitchAt: Date.now(),
          activeQuality: ceiling,
        };
        requestedQualityRef.current = ceiling;
        sendStreamPrefs(ceiling, requestedFpsRef.current);
      }
      return;
    }
    const order: ControllerPreferences["quality"][] = ["eco", "balanced", "original"];
    const labels: Record<ControllerPreferences["quality"], string> = {
      eco: "省流",
      balanced: "均衡",
      original: "原画",
    };
    const timer = window.setInterval(() => {
      const { rttMs, packetLoss } = latestStatsRef.current;
      if (rttMs == null && packetLoss == null) return;
      const isBad =
        (packetLoss != null && packetLoss >= ABR_THRESHOLDS.badPacketLossPct) ||
        (rttMs != null && rttMs >= ABR_THRESHOLDS.badRttMs);
      const isGood =
        (packetLoss == null || packetLoss <= ABR_THRESHOLDS.goodPacketLossPct) &&
        (rttMs != null && rttMs <= ABR_THRESHOLDS.goodRttMs);
      const abr = abrStateRef.current;
      if (isBad) {
        abr.badStreak += 1;
        abr.goodStreak = 0;
      } else if (isGood) {
        abr.goodStreak += 1;
        abr.badStreak = 0;
      } else {
        abr.badStreak = 0;
        abr.goodStreak = 0;
      }

      const now = Date.now();
      const curIdx = order.indexOf(abr.activeQuality);
      const ceilingIdx = order.indexOf(userCeilingQualityRef.current);

      if (
        abr.badStreak >= ABR_THRESHOLDS.downgradeStreak &&
        curIdx > 0 &&
        now - abr.lastSwitchAt >= ABR_THRESHOLDS.downgradeCooldownMs
      ) {
        const nextQ = order[curIdx - 1];
        abr.activeQuality = nextQ;
        abr.badStreak = 0;
        abr.goodStreak = 0;
        abr.lastSwitchAt = now;
        requestedQualityRef.current = nextQ;
        sendStreamPrefs(nextQ, requestedFpsRef.current);
        showToast(`网络波动，画质已自动调整为${labels[nextQ]}`, 3000);
      } else if (
        abr.goodStreak >= ABR_THRESHOLDS.upgradeStreak &&
        curIdx < ceilingIdx &&
        now - abr.lastSwitchAt >= ABR_THRESHOLDS.upgradeCooldownMs
      ) {
        const nextQ = order[curIdx + 1];
        abr.activeQuality = nextQ;
        abr.badStreak = 0;
        abr.goodStreak = 0;
        abr.lastSwitchAt = now;
        requestedQualityRef.current = nextQ;
        sendStreamPrefs(nextQ, requestedFpsRef.current);
        showToast(`网络恢复，画质已恢复为${labels[nextQ]}`, 3000);
      }
    }, 1000);
    return () => clearInterval(timer);
  }, [connState, abrEnabled]);
}
