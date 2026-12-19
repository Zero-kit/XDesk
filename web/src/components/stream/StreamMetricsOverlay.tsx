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

export function StreamMetricsOverlay({
  expanded,
  onToggleExpanded,
  transportMode,
  stats,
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
  const health =
    rtt >= 180 || loss >= 5
      ? "网络较差"
      : rtt >= 80 || loss >= 1
        ? "网络波动"
        : "网络良好";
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

  return (
    <footer className="relative z-20 p-4 flex items-end justify-between gap-3 pointer-events-none">
      <div
        className="pointer-events-auto flex flex-col items-start gap-2"
        onClick={(e) => e.stopPropagation()}
        onMouseDown={(e) => e.stopPropagation()}
        onMouseUp={(e) => e.stopPropagation()}
        onMouseMove={(e) => e.stopPropagation()}
      >
        {expanded && (
          <div className="bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md shadow-md border border-light-border dark:border-dark-border rounded-lg px-3.5 py-2.5 font-mono text-[11px] text-light-on-surface dark:text-dark-on-surface tabular-nums grid grid-cols-[auto_1fr] gap-x-6 gap-y-1 [&>span:nth-child(even)]:text-right animate-panel-enter">
            <span className="text-light-muted-text dark:text-dark-muted-text">连接方式</span>
            <span>
              {transportMode === "ws-relay"
                ? "WS 中转"
                : stats.routeType === "lan"
                  ? "局域网直连 (WebRTC)"
                  : stats.routeType === "p2p"
                    ? "P2P 直连 (WebRTC)"
                    : stats.routeType === "turn"
                      ? "TURN 中继 (WebRTC)"
                      : "WebRTC"}
            </span>
            {connectedEndpoint && (
              <>
                <span className="text-light-muted-text dark:text-dark-muted-text">{endpointLabel}</span>
                <span>{connectedEndpoint}</span>
              </>
            )}
            <span className="text-light-muted-text dark:text-dark-muted-text">累计流量</span>
            <span>{(mediaBytes / 1048576).toFixed(2)} MiB</span>
            <span className="text-light-muted-text dark:text-dark-muted-text">采集 / 发送</span>
            <span>
              {rates.capture !== undefined ? `${rates.capture}` : "—"} /{" "}
              {rates.send !== undefined ? `${rates.send}` : "—"} FPS
            </span>
            <span className="text-light-muted-text dark:text-dark-muted-text">视频丢包</span>
            <span>{stats.packetLoss != null ? `${stats.packetLoss.toFixed(1)}%` : "—"}</span>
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
                <span>{hostPipeline}</span>
              </>
            )}
            {stats.codec && (
              <>
                <span className="text-light-muted-text dark:text-dark-muted-text">编码格式</span>
                <span>{stats.codec}</span>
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
          title={`${health} · ${expanded ? "收起调试详情" : "点击展开调试详情"}`}
          className="bg-light-surface/90 dark:bg-dark-surface/90 hover:bg-light-surface dark:hover:bg-dark-surface shadow-sm border border-light-border dark:border-dark-border rounded-full px-3.5 py-1 inline-flex items-center gap-2 transition-colors"
        >
          <span
            className={`w-2 h-2 rounded-full shrink-0 ${
              rtt >= 180 || loss >= 5
                ? "bg-error"
                : rtt >= 80 || loss >= 1
                  ? "bg-warning"
                  : "bg-online"
            }`}
          />
          <span className="font-mono text-[12px] text-light-on-surface dark:text-dark-on-surface tabular-nums">
            {transportMode === "ws-relay"
              ? "WS 中转"
              : stats.routeType === "lan"
                ? "局域网"
                : stats.routeType === "p2p"
                  ? "P2P"
                  : stats.routeType === "turn"
                    ? "TURN 中继"
                    : "直连"}
            {connectedEndpoint ? ` · ${connectedEndpoint}` : ""}
            {stats.rttMs !== null ? ` · ${stats.rttMs}ms` : ""}
            {` · ${stats.fps !== null ? `${stats.fps} FPS` : "— FPS"}`}
            {stats.videoKbps !== null
              ? ` · ${
                  stats.videoKbps >= 1000
                    ? `${(stats.videoKbps / 1000).toFixed(1)} Mbps`
                    : `${stats.videoKbps.toFixed(0)} kbps`
                }`
              : ""}
            {videoWidth > 0 && videoHeight > 0 ? ` · ${videoWidth}×${videoHeight}` : ""}
          </span>
          {expanded ? (
            <ChevronDown className="w-3.5 h-3.5 text-light-muted-text dark:text-dark-muted-text" />
          ) : (
            <ChevronUp className="w-3.5 h-3.5 text-light-muted-text dark:text-dark-muted-text" />
          )}
        </button>
      </div>
    </footer>
  );
}
