import { ChevronDown, ChevronUp } from "lucide-react";
import { getServerBaseUrl } from "../../lib/platform";
import { ControllerPreferences, SmartMouseMode } from "../../lib/prefs";

export interface StreamTelemetryStats {
  rttMs: number | null;
  fps: number | null;
  videoKbps: number | null;
  audioKbps?: number | null;
  packetLoss?: number | null;
  codec: string;
  routeType?: "lan" | "p2p" | "turn" | "ws" | "";
  remoteIP?: string;
}

interface StreamMetricsOverlayProps {
  expanded: boolean;
  onToggleExpanded: () => void;
  transportMode: "p2p" | "ws-relay";
  stats: StreamTelemetryStats;
  fpsHistory: number[];
  fpsCap?: number;
  mediaBytes: number;
  rates: { capture?: number; send?: number; audioFailed?: boolean };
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
  if (kbps === null || kbps <= 0) return "—";
  if (kbps >= 1000) return `${(kbps / 1000).toFixed(1)} Mbps`;
  return `${kbps.toFixed(0)} kbps`;
}

export function StreamMetricsOverlay({
  expanded,
  onToggleExpanded,
  transportMode,
  stats,
  fpsHistory,
  fpsCap = 60,
  mediaBytes,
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

  const rtt = stats.rttMs ?? 0;
  const loss = stats.packetLoss ?? 0;
  const dotColor =
    rtt >= 180 || loss >= 5
      ? "bg-error"
      : rtt >= 80 || loss >= 1
        ? "bg-warning"
        : "bg-online";

  const modeLabel =
    transportMode === "ws-relay"
      ? "WS 中转"
      : stats.routeType === "lan"
        ? "局域网直连"
        : stats.routeType === "p2p"
          ? "P2P 直连"
          : stats.routeType === "turn"
            ? "TURN 中继"
            : "WebRTC";

  const codecLabel = stats.codec ? stats.codec.toUpperCase() : "—";

  const rttColor =
    stats.rttMs === null
      ? "text-light-on-surface dark:text-dark-on-surface"
      : stats.rttMs <= 35
        ? "text-emerald-text dark:text-online"
        : stats.rttMs <= 80
          ? "text-amber-600 dark:text-amber-400"
          : "text-error-text dark:text-error";

  const lossColor =
    stats.packetLoss != null && stats.packetLoss > 0
      ? stats.packetLoss >= 2
        ? "text-error-text dark:text-error"
        : "text-amber-600 dark:text-amber-400"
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
      ? "中转节点"
      : stats.routeType === "turn"
        ? "TURN 节点"
        : stats.routeType === "lan"
          ? "远端内网 IP"
          : "远端公网 IP";

  // Build 30s FPS sparkline SVG paths
  const maxFps = Math.max(60, fpsCap, ...fpsHistory);
  const svgW = 286;
  const svgH = 30;
  let linePath = "";
  let areaPath = "";
  if (fpsHistory.length >= 2) {
    const pts = fpsHistory.map((v, i) => {
      const x = (svgW * i) / (fpsHistory.length - 1);
      const y = svgH - (svgH * Math.max(0, Math.min(maxFps, v))) / maxFps;
      return [x.toFixed(1), y.toFixed(1)] as const;
    });
    linePath = pts.map(([x, y], i) => `${i === 0 ? "M" : "L"}${x},${y}`).join(" ");
    areaPath = `${linePath} L${svgW},${svgH} L0,${svgH} Z`;
  }

  return (
    <footer className="relative z-20 p-3.5 flex items-end justify-between gap-3 pointer-events-none">
      <div
        className="pointer-events-auto w-[326px] max-w-[calc(100vw-28px)] bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md shadow-lg border border-light-border dark:border-dark-border rounded-[10px] overflow-hidden animate-panel-enter"
        onClick={(e) => e.stopPropagation()}
        onMouseDown={(e) => e.stopPropagation()}
        onMouseUp={(e) => e.stopPropagation()}
        onMouseMove={(e) => e.stopPropagation()}
      >
        {/* Header Row (32px) — aligned with Windows/macOS/Linux native HUD */}
        <div className="h-8 px-3 border-b border-light-border dark:border-dark-border flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 min-w-0">
            <span className={`w-[7px] h-[7px] rounded-full shrink-0 ${dotColor}`} />
            <span className="text-[12px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate">
              性能监控
            </span>
          </div>
          <div className="flex items-center gap-1.5 shrink-0">
            <span className="px-1.5 py-0.5 rounded bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/35 dark:text-online text-[10px] font-medium leading-none">
              {modeLabel}
            </span>
            <span className="px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface font-mono text-[10px] font-semibold leading-none">
              {codecLabel}
            </span>
          </div>
        </div>

        {/* 2x3 Structured Metric Grid */}
        <div className="px-3 pt-2.5 pb-2 grid grid-cols-3 gap-x-2 gap-y-2 tabular-nums">
          <div className="min-w-0">
            <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">实时帧率</div>
            <div className="font-mono text-[13px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate">
              {stats.fps !== null ? `${stats.fps} FPS` : "—"}
            </div>
          </div>
          <div className="min-w-0">
            <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">网络延迟</div>
            <div className={`font-mono text-[13px] font-semibold truncate ${rttColor}`}>
              {stats.rttMs !== null ? `${stats.rttMs} ms` : "—"}
            </div>
          </div>
          <div className="min-w-0">
            <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">实时码率</div>
            <div className="font-mono text-[13px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate">
              {formatBitrate(stats.videoKbps)}
            </div>
          </div>
          <div className="min-w-0">
            <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">画面分辨率</div>
            <div className="font-mono text-[13px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate">
              {videoWidth > 0 && videoHeight > 0 ? `${videoWidth}×${videoHeight}` : "—"}
            </div>
          </div>
          <div className="min-w-0">
            <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">视频丢包</div>
            <div className={`font-mono text-[13px] font-semibold truncate ${lossColor}`}>
              {stats.packetLoss != null ? `${stats.packetLoss.toFixed(1)}%` : "0.0%"}
            </div>
          </div>
          <div className="min-w-0">
            <div className="text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text">远端音频</div>
            <div
              className={`font-mono text-[13px] font-semibold truncate ${
                audioOn && !rates.audioFailed
                  ? "text-emerald-text dark:text-online"
                  : "text-light-muted-text dark:text-dark-muted-text"
              }`}
            >
              {audioOn ? (rates.audioFailed ? "不可用" : "开启") : "静音"}
            </div>
          </div>
        </div>

        {/* 30s Live FPS Sparkline */}
        <div className="mx-3 mb-2 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border px-2 py-1.5">
          <div className="flex items-center justify-between text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text mb-1">
            <span>FPS 趋势 (30s)</span>
            <span className="font-mono tabular-nums">上限 {fpsCap}</span>
          </div>
          <svg viewBox={`0 0 ${svgW} ${svgH}`} className="w-full h-[30px] block overflow-visible">
            {areaPath && (
              <path
                d={areaPath}
                className="fill-emerald-500/15 dark:fill-emerald-400/15"
              />
            )}
            {linePath && (
              <path
                d={linePath}
                fill="none"
                strokeWidth="1.6"
                strokeLinejoin="round"
                strokeLinecap="round"
                className="stroke-emerald-600 dark:stroke-emerald-400"
              />
            )}
          </svg>
        </div>

        {/* Collapsible WebRTC Debug Details */}
        {expanded && (
          <div className="mx-3 mb-2 pt-2 border-t border-light-border dark:border-dark-border font-mono text-[11px] text-light-on-surface dark:text-dark-on-surface tabular-nums grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 [&>span:nth-child(even)]:text-right">
            {connectedEndpoint && (
              <>
                <span className="text-light-muted-text dark:text-dark-muted-text">{endpointLabel}</span>
                <span className="truncate">{connectedEndpoint}</span>
              </>
            )}
            <span className="text-light-muted-text dark:text-dark-muted-text">累计流量</span>
            <span>{(mediaBytes / 1048576).toFixed(2)} MiB</span>
            <span className="text-light-muted-text dark:text-dark-muted-text">采集 / 发送</span>
            <span>
              {rates.capture !== undefined ? `${rates.capture}` : "—"} /{" "}
              {rates.send !== undefined ? `${rates.send}` : "—"} FPS
            </span>
            <span className="text-light-muted-text dark:text-dark-muted-text">音频码率</span>
            <span>
              {audioOn
                ? stats.audioKbps != null
                  ? `${stats.audioKbps.toFixed(1)} kbps`
                  : "—"
                : "静音"}
            </span>
            {hostPipeline && (
              <>
                <span className="text-light-muted-text dark:text-dark-muted-text">编码管线</span>
                <span className="truncate">{hostPipeline}</span>
              </>
            )}
            <span className="text-light-muted-text dark:text-dark-muted-text">自适应码率</span>
            <span>
              {!abrEnabled
                ? "关闭"
                : appliedQuality && appliedQuality !== ceilingQuality
                  ? `已降档 (${appliedQuality === "eco" ? "省流" : "均衡"})`
                  : "开启"}
            </span>
            <span className="text-light-muted-text dark:text-dark-muted-text">智能鼠标</span>
            <span>
              {smartMouse === "absolute"
                ? "绝对指针"
                : smartMouse === "relative" || remoteCursorLocked
                  ? pointerLocked
                    ? "3D 锁定"
                    : "3D 锁定 (点击画面生效)"
                  : "菜单自由态"}
            </span>
          </div>
        )}

        <button
          type="button"
          onClick={onToggleExpanded}
          className="w-full h-6 px-3 border-t border-light-border dark:border-dark-border bg-light-surface-subtle/60 dark:bg-dark-surface-subtle/60 hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text flex items-center justify-between transition-colors"
        >
          <span>{expanded ? "收起详细调试信息" : "展开详细调试信息"}</span>
          {expanded ? <ChevronDown className="w-3 h-3" /> : <ChevronUp className="w-3 h-3" />}
        </button>
      </div>
    </footer>
  );
}
