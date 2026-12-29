import { tr } from "../../i18n/index.ts";
import { useRef, useState } from "react";
import { ChevronDown, ChevronUp } from "lucide-react";
import type { StreamStats } from "../../hooks/useStreamStatsAndAbr";
import type { StreamRates } from "../../lib/streamControl";
import { getServerBaseUrl } from "../../lib/platform";
import { readStreamSetting, writeStreamSetting } from "../../lib/streamStorage";
import { ControllerPreferences, SmartMouseMode } from "../../lib/prefs";

function useMetricsPanel() {
  const [compact, setCompact] = useState(() => readStreamSetting("xdesk.metrics.mode") !== "full");
  const [corner, setCorner] = useState(() => readStreamSetting("xdesk.metrics.corner") || "bottom-left");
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
      writeStreamSetting("xdesk.metrics.corner", next);
    },
    onPointerCancel() {
      drag.current = null;
      if (panel.current) panel.current.style.transform = "";
    },
    onClick(e: React.MouseEvent<HTMLButtonElement>) {
      if (e.detail && drag.current?.moved) return;
      setCompact(!compact);
      writeStreamSetting("xdesk.metrics.mode", compact ? "full" : "compact");
    },
  };
  return { compact, panel, corner, handle };
}

interface StreamMetricsOverlayProps {
  expanded: boolean;
  onToggleExpanded: () => void;
  transportMode: "p2p" | "ws-relay";
  firstFrameMs?: number;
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
  firstFrameMs,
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
  const presentation = transportMode === "ws-relay" ? tr("canvasFps")
    : stats.presentationSource === "compositor" ? tr("compositorFps") : tr("currentFps");
  const stages = [
    [tr("captureFps"), rates.capture], [tr("encodeFps"), rates.encode], [tr("sendFps"), rates.send],
    [tr("receiveFps"), stats.receivedFps], [tr("decodeFps"), stats.decodedFps],
  ] as const;
  const rtt = stats.rttMs ?? 0;
  const loss = stats.packetLoss ?? 0;
  const dotColor = rtt >= 180 || loss >= 5 ? "bg-error"
    : rtt >= 80 || loss >= 1 ? "bg-warning"
    : stats.rttMs == null ? "bg-muted-foreground " : "bg-online";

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
      ? "text-card-foreground "
      : stats.rttMs <= 35
        ? "text-emerald-text"
        : stats.rttMs <= 80
          ? "text-warning"
          : "text-hud-danger";

  const lossColor =
    stats.packetLoss != null && stats.packetLoss > 0
      ? stats.packetLoss >= 2
        ? "text-hud-danger"
        : "text-warning"
      : " ";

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
          className="touch-none cursor-grab active:cursor-grabbing flex items-center gap-2 flex-wrap max-w-[calc(100vw-28px)] rounded-full px-3 py-2 bg-stream-background/85 text-hud-text shadow-sm text-xs tabular-nums whitespace-nowrap"
        >
          <span className={`w-2 h-2 rounded-full shrink-0 ${dotColor}`} />
          <span>{presentation} {stats.fps ?? "—"} FPS</span>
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
            className="w-full touch-none cursor-grab active:cursor-grabbing h-8 px-3 border-b border-border flex items-center justify-between gap-2"
          >
            <span className="flex items-center gap-2 min-w-0">
              <span className={`w-[7px] h-[7px] rounded-full shrink-0 ${dotColor}`} />
              <span className="text-[12px] font-semibold text-card-foreground truncate">
                {tr("performanceMonitor")}
              </span>
            </span>
            <span className="flex items-center gap-1.5 shrink-0">
              <span className="px-1.5 py-0.5 rounded bg-emerald-surface border border-emerald-border text-emerald-text dark:border-online/35 text-[10px] font-medium leading-none">
                {modeLabel}
              </span>
              <span className="px-1.5 py-0.5 rounded bg-muted border border-border text-card-foreground font-mono text-[10px] font-semibold leading-none">
                {codecLabel}
              </span>
            </span>
            <ChevronDown className="w-3 h-3 shrink-0" />
          </button>

          {/* 2x3 Structured Metric Grid */}
          <div className="px-3 pt-2.5 pb-2 grid grid-cols-3 gap-x-2 gap-y-2 tabular-nums">
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-muted-foreground">{presentation}</div>
              <div className="font-mono text-[13px] font-semibold text-card-foreground truncate">
                {stats.fps !== null ? `${stats.fps} FPS` : "—"}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-muted-foreground">{tr("latency")}</div>
              <div className={`font-mono text-[13px] font-semibold truncate ${rttColor}`}>
                {stats.rttMs !== null ? `${stats.rttMs} ms` : "—"}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-muted-foreground">{tr("videoRxRate")}</div>
              <div className="font-mono text-[13px] font-semibold text-card-foreground truncate">
                {formatBitrate(stats.videoKbps)}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-muted-foreground">{tr("resolution")}</div>
              <div className="font-mono text-[13px] font-semibold text-card-foreground truncate">
                {videoWidth > 0 && videoHeight > 0 ? `${videoWidth}×${videoHeight}` : "—"}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-muted-foreground">{tr("videoLoss")}</div>
              <div className={`font-mono text-[13px] font-semibold truncate ${lossColor}`}>
                {stats.packetLoss != null ? `${stats.packetLoss.toFixed(1)}%` : "—"}
              </div>
            </div>
            <div className="min-w-0">
              <div className="text-[10px] font-medium text-muted-foreground">{tr("remoteAudio")}</div>
              <div
                className={`font-mono text-[13px] font-semibold truncate ${
                  audioOn && !rates.audioFailed
                    ? "text-emerald-text"
                    : "text-muted-foreground "
                }`}
              >
                {audioOn ? (rates.audioFailed ? tr("unavailable") : tr("on")) : tr("muted")}
              </div>
            </div>
          </div>

          <dl className="mx-3 mb-2 grid grid-cols-5 gap-1 text-center tabular-nums" data-tip={tr("missingFps")}>
            {stages.map(([label, value]) =>
              <div key={label} className="min-w-0">
                <dt className="text-[10px] text-muted-foreground">{label}</dt>
                <dd className="text-xs font-mono font-medium">{value ?? "—"}</dd>
              </div>)}
          </dl>

          {/* 30s Live FPS Sparkline */}
          <div className="mx-3 mb-2 rounded-md bg-muted border border-border px-2 py-1.5">
            <div className="flex items-center justify-between text-[10px] font-medium text-muted-foreground mb-1">
              <span>{tr("fpsTrend30s", presentation)}</span>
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
            <div className="mx-3 mb-2 pt-2 border-t border-border font-mono text-[11px] text-card-foreground tabular-nums grid grid-cols-[auto_minmax(0,1fr)] [&>span]:min-w-0 [&>span]:break-all gap-x-4 gap-y-1 [&>span:nth-of-type(even)]:text-right">
              {connectedEndpoint && (
                <>
                  <span className="text-muted-foreground">{endpointLabel}</span>
                  <span className="truncate" data-tip={connectedEndpoint} data-tip-truncate>{connectedEndpoint}</span>
                </>
              )}
              <span className="text-muted-foreground">{tr("totalTraffic")}</span>
              <span>{(mediaBytes / 1048576).toFixed(2)} MiB</span>
              <span className="text-muted-foreground">{tr("videoTargetRate")}</span>
              <span>{formatBitrate(targetKbps ?? null)}</span>
              <span className="text-muted-foreground">{tr("encoderSetting")}</span>
              <span>{formatBitrate(encoderKbps ?? null)}</span>
              <span className="text-muted-foreground">{tr("hostVideoTxRate")}</span>
              <span>{formatBitrate(rates.videoSendKbps ?? null)}</span>
              {rates.encodeP50Ms != null && (
                <>
                  <span className="text-muted-foreground">{tr("hostEncodeLatency")}</span>
                  <span>
                    {rates.encodeP50Ms.toFixed(1)} / {(rates.encodeP95Ms ?? rates.encodeP50Ms).toFixed(1)} ms
                  </span>
                </>
              )}
              {rates.sendP50Ms != null && (
                <>
                  <span className="text-muted-foreground">{tr("hostSendLatency")}</span>
                  <span>
                    {rates.sendP50Ms.toFixed(1)} / {(rates.sendP95Ms ?? rates.sendP50Ms).toFixed(1)} ms
                  </span>
                </>
              )}
              {firstFrameMs != null && <>
                <span className="text-muted-foreground">{tr("routeFirstFrame")}</span>
                <span>{firstFrameMs} ms</span>
              </>}
              {transportMode === "p2p" && <>
                {stats.jitterMs != null && <><span className="text-muted-foreground">{tr("jitterWait")}</span><span>{stats.jitterMs.toFixed(1)} ms</span></>}
                {stats.decodeMs != null && <><span className="text-muted-foreground">{tr("rtcDecode")}</span><span>{stats.decodeMs.toFixed(1)} ms</span></>}
                {stats.freezes != null && stats.frozenSeconds != null && <>
                  <span className="text-muted-foreground">{tr("rtcFreezes")}</span>
                  <span>{stats.freezes} / {stats.frozenSeconds.toFixed(1)} s</span>
                </>}
              </>}
              {stats.decodeP50Ms != null && (
                <>
                  <span className="text-muted-foreground">{tr("decodePresentLatency")}</span>
                  <span>
                    {stats.decodeP50Ms.toFixed(1)} / {(stats.decodeP95Ms ?? stats.decodeP50Ms).toFixed(1)} ms
                  </span>
                </>
              )}
              {rates.keyframeCount != null && rates.keyframeCount > 0 && (
                <>
                  <span className="text-muted-foreground">{tr("keyframeStats")}</span>
                  <span>
                    {rates.keyframeCount}/s · {(rates.keyframeAvgKB ?? 0).toFixed(0)} KB
                  </span>
                </>
              )}
              <span className="text-muted-foreground">{tr("audioBitrate")}</span>
              <span>{audioOn ? (stats.audioKbps != null ? `${stats.audioKbps.toFixed(1)} kbps` : "—") : tr("muted")}</span>
              {codecNote && !fixedProfile && (
                <p className="col-span-2 text-hud-muted whitespace-normal [overflow-wrap:anywhere]">{codecNote}</p>
              )}
              {hostPipeline && (
                <>
                  <span className="text-muted-foreground">{tr("encodingPipeline")}</span>
                  <span className="select-text">{hostPipeline}</span>
                </>
              )}
              {!fixedProfile && <>
              <span className="text-muted-foreground">{tr("adaptiveBitrate")}</span>
              <span>
                {!abrEnabled
                  ? tr("off")
                  : appliedQuality && appliedQuality !== ceilingQuality
                    ? tr("reduced", appliedQuality === "eco" ? tr("dataSaver") : tr("balanced"))
                    : tr("on")}
              </span>
              </>}
              {!fixedProfile && !viewOnly && <>
              <span className="text-muted-foreground">{tr("smartMouse")}</span>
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
            className="w-full min-h-6 px-3 border-t border-border bg-muted/60 hover:bg-muted text-[10px] font-medium text-muted-foreground flex items-center justify-between transition-colors [@media(any-pointer:coarse)]:min-h-10"
          >
            <span>{expanded ? tr("hideDebugDetails") : tr("showDebugDetails")}</span>
            {expanded ? <ChevronDown className="w-3 h-3" /> : <ChevronUp className="w-3 h-3" />}
          </button>
        </div>
      )}
    </footer>
  );
}
