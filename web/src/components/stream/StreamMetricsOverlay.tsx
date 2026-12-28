import { tr } from "../../i18n/index.ts";
import { useRef, useState } from "react";
import { ChevronDown, ChevronUp } from "lucide-react";
import type { StreamStats } from "../../hooks/useStreamStatsAndAbr";
import type { StreamRates } from "../../lib/streamControl";
import { getServerBaseUrl } from "../../lib/platform";
import { ControllerPreferences, SmartMouseMode } from "../../lib/prefs";

function useMetricsPanel() {
  const [compact, setCompact] = useState(() => localStorage.getItem("xdesk.metrics.mode") !== "full");
  const [corner, setCorner] = useState(() => localStorage.getItem("xdesk.metrics.corner") || "bottom-left");
  const panel = useRef<HTMLElement>(null);
  const drag = useRef<{ x: number; y: number; moved: boolean } | null>(null);
  const handle = {
    onPointerDown(e: React.PointerEvent<HTMLButtonElement>) {
      if (!e.isPrimary || e.button !== 0) return;
      e.currentTarget.setPointerCapture(e.pointerId);
      drag.current = { x: e.clientX, y: e.clientY, moved: false };
    },
    onPointerMove(e: React.PointerEvent<HTMLButtonElement>) {
      const start = drag.current;
      if (!start || !panel.current || !e.currentTarget.hasPointerCapture(e.pointerId)) return;
      const dx = e.clientX - start.x,
        dy = e.clientY - start.y;
      if (Math.hypot(dx, dy) < 5 && !start.moved) return;
      start.moved = true;
      panel.current.style.transform = `translate(${dx}px,${dy}px)`;
    },
    onPointerUp(e: React.PointerEvent<HTMLButtonElement>) {
      if (panel.current) panel.current.style.transform = "";
      if (!drag.current?.moved) return;
      const next =
        (e.clientY < window.innerHeight / 2 ? "top" : "bottom") +
        (e.clientX < window.innerWidth / 2 ? "-left" : "-right");
      setCorner(next);
      localStorage.setItem("xdesk.metrics.corner", next);
    },
    onPointerCancel() {
      drag.current = null;
      if (panel.current) panel.current.style.transform = "";
    },
    onClick(e: React.MouseEvent<HTMLButtonElement>) {
      if (e.detail && drag.current?.moved) return;
      setCompact(!compact);
      localStorage.setItem("xdesk.metrics.mode", compact ? "full" : "compact");
    },
  };
  return { compact, panel, corner, handle };
}

interface StreamMetricsOverlayProps {
  expanded: boolean;
  onToggleExpanded: () => void;
  transportMode: "p2p" | "ws-relay";
  stats: StreamStats;
  codecNote?: string;
  fpsHistory: number[];
  fpsCap?: number;
  fixedProfile?: boolean;
  viewOnly: boolean;
  mediaBytes: number;
  targetKbps?: number;
  encoderKbps?: number;
  rates: StreamRates;
  audioOn: boolean;
  hostPipeline: string;
  abrEnabled: boolean;
  appliedQuality: ControllerPreferences["quality"] | null;
  ceilingQuality: ControllerPreferences["quality"];
  smartMouse: SmartMouseMode;
  remoteCursorLocked: boolean;
  pointerLocked: boolean;
  videoWidth: number;
  videoHeight: number;
}

function formatBitrate(kbps: number | null): string {
  if (kbps === null || kbps < 0) return "—";
  if (kbps >= 1000) return `${(kbps / 1000).toFixed(1)} Mbps`;
  return `${kbps.toFixed(0)} kbps`;
}

export function StreamMetricsOverlay({
  expanded,
  onToggleExpanded,
  transportMode,
  stats,
  codecNote,
  fpsHistory,
  fpsCap = 60,
  fixedProfile = false,
  viewOnly,
  mediaBytes,
  targetKbps,
  encoderKbps,
  rates,
  audioOn,
  hostPipeline,
  abrEnabled,
  appliedQuality,
  ceilingQuality,
  smartMouse,
  remoteCursorLocked,
  pointerLocked,
  videoWidth,
  videoHeight,
}: StreamMetricsOverlayProps) {
  const { compact, panel, corner, handle } = useMetricsPanel();
  const rtt = stats.rttMs ?? 0;
  const loss = stats.packetLoss ?? 0;
  const dotColor = rtt >= 180 || loss >= 5 ? "bg-error"
    : rtt >= 80 || loss >= 1 ? "bg-warning"
    : stats.rttMs == null ? "bg-light-muted-text dark:bg-dark-muted-text" : "bg-online";

  const modeLabel =
    transportMode === "ws-relay"
      ? tr("wsRelay")
      : stats.routeType === "lan"
        ? tr("directLan")
        : stats.routeType === "p2p"
          ? tr("directP2p")
          : stats.routeType === "turn"
            ? tr("turnRelay")
            : "WebRTC";

  const codecLabel = stats.codec ? stats.codec.toUpperCase() : "—";

  const rttColor =
    stats.rttMs === null
      ? "text-light-on-surface dark:text-dark-on-surface"
      : stats.rttMs <= 35
        ? "text-emerald-text dark:text-online"
        : stats.rttMs <= 80
          ? "text-warning"
          : "text-hud-danger";

  const lossColor =
    stats.packetLoss != null && stats.packetLoss > 0
      ? stats.packetLoss >= 2
        ? "text-hud-danger"
        : "text-warning"
      : "text-light-on-surface dark:text-dark-on-surface";

  const relayHost = (() => {
    try {
      return new URL(getServerBaseUrl()).host;
    } catch {
      return "";
    }
  })();
  const connectedEndpoint = transportMode === "ws-relay" ? relayHost : stats.remoteIP || "";
  const endpointLabel =
    transportMode === "ws-relay"
      ? tr("relayNode")
      : stats.routeType === "turn"
        ? tr("turnNode")
        : stats.routeType === "lan"
          ? tr("remoteLanIp")
          : tr("remotePublicIp");

  // Build 30s FPS sparkline SVG paths
  const maxFps = Math.max(60, fpsCap, ...fpsHistory);
  const svgW = 286;
  const svgH = 30;
  let linePath = "";
  let areaPath = "";
  if (!compact && fpsHistory.length >= 2) {
    const pts = fpsHistory.map((v, i) => {
      const x = (svgW * i) / (fpsHistory.length - 1);
      const y = svgH - (svgH * Math.max(0, Math.min(maxFps, v))) / maxFps;
      return [x.toFixed(1), y.toFixed(1)] as const;
    });
    linePath = pts.map(([x, y], i) => `${i === 0 ? "M" : "L"}${x},${y}`).join(" ");
    areaPath = `${linePath} L${svgW},${svgH} L0,${svgH} Z`;
  }

  return (
    <footer
      ref={panel}
      data-corner={corner}
      className={`dark relative z-[19] flex flex-col pointer-events-auto cursor-default text-hud-text
        ${corner.startsWith("top") ? "mb-auto" : ""}
        ${corner.endsWith("right") ? "self-end" : "self-start"}`}
      onClick={(e) => e.stopPropagation()}
      onMouseDown={(e) => e.stopPropagation()}
      onMouseUp={(e) => e.stopPropagation()}
      onMouseMove={(e) => e.stopPropagation()}
      onWheel={(e) => e.stopPropagation()}
      onTouchStart={(e) => e.stopPropagation()}
      onTouchMove={(e) => e.stopPropagation()}
      onTouchEnd={(e) => e.stopPropagation()}
    >
      {compact ? (
        <button
          type="button"
          {...handle}
          aria-expanded={false}
          data-tip={tr("expandMetricsHint")}
          className="touch-none cursor-grab active:cursor-grabbing flex items-center gap-2 flex-wrap max-w-[calc(100vw-28px)] rounded-full px-3 py-2 bg-dark-background/85 text-hud-text shadow-sm text-xs tabular-nums whitespace-nowrap"
        >
          <span className={`w-2 h-2 rounded-full shrink-0 ${dotColor}`} />
          <span>{stats.fps ?? "—"} FPS</span>
          <span className={rtt >= 180 ? "text-hud-danger" : rtt >= 80 ? "text-warning" : ""}>
            {stats.rttMs ?? "—"} ms
          </span>
          <span>{formatBitrate(stats.videoKbps)}</span>
          <span className="truncate text-hud-muted">{modeLabel.split(" ")[0]}</span>
        </button>
      ) : (
        <div className="w-[326px] max-w-[calc(100vw-28px)] max-h-full overscroll-contain bg-hud-surface/95 backdrop-blur-md shadow-lg border border-hud-border rounded-md overflow-y-auto animate-panel-enter">
          <button
            type="button"
            {...handle}
            aria-expanded={true}
            data-tip={tr("collapseMetricsHint")}
            className="w-full touch-none cursor-grab active:cursor-grabbing h-8 px-3 border-b border-light-border dark:border-dark-border flex items-center justify-between gap-2"
          >
            <span className="flex items-center gap-2 min-w-0">
              <span className={`w-[7px] h-[7px] rounded-full shrink-0 ${dotColor}`} />
              <span className="text-[12px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate">
                {tr("performanceMonitor")}
              </span>
            </span>
            <span className="flex items-center gap-1.5 shrink-0">
              <span className="px-1.5 py-0.5 rounded bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/35 dark:text-online text-[10px] font-medium leading-none">
                {modeLabel}
              </span>
              <span className="px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface font-mono text-[10px] font-semibold leading-none">
                {codecLabel}
              </span>
            </span>
            <ChevronDown className="w-3 h-3 shrink-0" />
          </button>

          {/* 2x3 Structured Metric Grid */}
          <div className="px-3 pt-2.5 pb-2 grid grid-cols-3 gap-x-2 gap-y-2 tabular-nums">
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">{tr("currentFps")}</div>
              <div className="font-mono text-[13px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate">
                {stats.fps !== null ? `${stats.fps} FPS` : "—"}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">{tr("latency")}</div>
              <div className={`font-mono text-[13px] font-semibold truncate ${rttColor}`}>
                {stats.rttMs !== null ? `${stats.rttMs} ms` : "—"}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">{tr("videoRxRate")}</div>
              <div className="font-mono text-[13px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate">
                {formatBitrate(stats.videoKbps)}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">{tr("resolution")}</div>
              <div className="font-mono text-[13px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate">
                {videoWidth > 0 && videoHeight > 0 ? `${videoWidth}×${videoHeight}` : "—"}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">{tr("videoLoss")}</div>
              <div className={`font-mono text-[13px] font-semibold truncate ${lossColor}`}>
                {stats.packetLoss != null ? `${stats.packetLoss.toFixed(1)}%` : "—"}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">{tr("remoteAudio")}</div>
              <div
                className={`font-mono text-[13px] font-semibold truncate ${
                  audioOn && !rates.audioFailed
                    ? "text-emerald-text dark:text-online"
                    : "text-light-muted-text dark:text-dark-muted-text"
                }`}
              >
                {audioOn ? (rates.audioFailed ? tr("unavailable") : tr("on")) : tr("muted")}
              </div>
            </div>
          </div>

          {/* 30s Live FPS Sparkline */}
          <div className="mx-3 mb-2 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border px-2 py-1.5">
            <div className="flex items-center justify-between text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text mb-1">
              <span>{tr("fpsTrend30s")}</span>
              <span className="font-mono tabular-nums">{tr("limitLabel")} {fpsCap || "—"}</span>
            </div>
            <svg viewBox={`0 0 ${svgW} ${svgH}`} className="w-full h-[30px] block overflow-visible">
              {areaPath && <path d={areaPath} className="fill-online/15" />}
              {linePath && (
                <path
                  d={linePath}
                  fill="none"
                  strokeWidth="1.6"
                  strokeLinejoin="round"
                  strokeLinecap="round"
                  className="stroke-emerald-text dark:stroke-online"
                />
              )}
            </svg>
          </div>

          {/* Collapsible WebRTC Debug Details */}
          {expanded && (
            <div className="mx-3 mb-2 pt-2 border-t border-light-border dark:border-dark-border font-mono text-[11px] text-light-on-surface dark:text-dark-on-surface tabular-nums grid grid-cols-[auto_minmax(0,1fr)] [&>span]:min-w-0 [&>span]:break-all gap-x-4 gap-y-1 [&>span:nth-child(even)]:text-right">
              {connectedEndpoint && (
                <>
                  <span className="text-light-muted-text dark:text-dark-muted-text">{endpointLabel}</span>
                  <span className="truncate" data-tip={connectedEndpoint} data-tip-truncate>{connectedEndpoint}</span>
                </>
              )}
              <span className="text-light-muted-text dark:text-dark-muted-text">{tr("totalTraffic")}</span>
              <span>{(mediaBytes / 1048576).toFixed(2)} MiB</span>
              <span className="text-light-muted-text dark:text-dark-muted-text">{tr("videoTargetRate")}</span>
              <span>{formatBitrate(targetKbps ?? null)}</span>
              <span className="text-light-muted-text dark:text-dark-muted-text">{tr("encoderSetting")}</span>
              <span>{formatBitrate(encoderKbps ?? null)}</span>
              <span className="text-light-muted-text dark:text-dark-muted-text">{tr("hostVideoTxRate")}</span>
              <span>{formatBitrate(rates.videoSendKbps ?? null)}</span>
              <span className="text-light-muted-text dark:text-dark-muted-text">{tr("captureSend")}</span>
              <span>
                {rates.capture !== undefined ? `${rates.capture}` : "—"} /{" "}
                {rates.send !== undefined ? `${rates.send}` : "—"} FPS
              </span>
              <span className="text-light-muted-text dark:text-dark-muted-text">{tr("audioBitrate")}</span>
              <span>{audioOn ? (stats.audioKbps != null ? `${stats.audioKbps.toFixed(1)} kbps` : "—") : tr("muted")}</span>
              {codecNote && !fixedProfile && (
                <span className="col-span-2 text-hud-muted whitespace-normal [overflow-wrap:anywhere]">{codecNote}</span>
              )}
              {hostPipeline && (
                <>
                  <span className="text-light-muted-text dark:text-dark-muted-text">{tr("encodingPipeline")}</span>
                  <span className="select-text">{hostPipeline}</span>
                </>
              )}
              {!fixedProfile && <>
              <span className="text-light-muted-text dark:text-dark-muted-text">{tr("adaptiveBitrate")}</span>
              <span>
                {!abrEnabled
                  ? tr("off")
                  : appliedQuality && appliedQuality !== ceilingQuality
                    ? tr("reduced", appliedQuality === "eco" ? tr("dataSaver") : tr("balanced"))
                    : tr("on")}
              </span>
              </>}
              {!fixedProfile && !viewOnly && <>
              <span className="text-light-muted-text dark:text-dark-muted-text">{tr("smartMouse")}</span>
              <span>
                {smartMouse === "absolute"
                  ? tr("absolutePointer")
                  : smartMouse === "relative" || remoteCursorLocked
                    ? pointerLocked
                      ? tr("label3dLock")
                      : tr("label3dLockClickToActivate")
                    : tr("freePointerInMenus")}
              </span>
              </>}
            </div>
          )}

          <button
            type="button"
            aria-expanded={expanded}
            onClick={onToggleExpanded}
            className="w-full h-6 px-3 border-t border-light-border dark:border-dark-border bg-light-surface-subtle/60 dark:bg-dark-surface-subtle/60 hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text flex items-center justify-between transition-colors"
          >
            <span>{expanded ? tr("hideDebugDetails") : tr("showDebugDetails")}</span>
            {expanded ? <ChevronDown className="w-3 h-3" /> : <ChevronUp className="w-3 h-3" />}
          </button>
        </div>
      )}
    </footer>
  );
}
