import { Download, Laptop, Monitor, MoreHorizontal, Pencil, Power, RefreshCw, RotateCw, Server, Smartphone, Tag, Trash2 } from "lucide-react";
import { Device } from "../../lib/api";
import { ClientMode } from "../../lib/platform";
import { compareSemver } from "../../lib/updater";
import { Button, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, Input } from "../ui";

interface DeviceCardProps {
  device: Device;
  index: number;
  mode: ClientMode;
  localDeviceId: string;
  serverVersion?: string;
  onlineCount: number;
  previewUrl?: string;
  refreshingPreview: boolean;
  menuOpen: boolean;
  confirmDelete: boolean;
  confirmCommand: "reboot" | "shutdown" | null;
  commandStatus?: string;
  renaming: boolean;
  renameText: string;
  editingMeta: boolean;
  metaGroup: string;
  metaNotes: string;
  waking: boolean;
  wakeStatus?: string;
  onRegisterEl: (id: string, el: HTMLElement | null) => void;
  onConnect: (device: Device) => void;
  onRefreshPreview: (id: string) => void;
  onToggleMenu: () => void;
  onStartRename: () => void;
  onRenameTextChange: (v: string) => void;
  onRenameSubmit: () => void;
  onStartEditMeta: () => void;
  onMetaGroupChange: (v: string) => void;
  onMetaNotesChange: (v: string) => void;
  onMetaCancel: () => void;
  onMetaSubmit: () => void;
  onRequestDelete: () => void;
  onConfirmDelete: () => void;
  onRequestCommand: (action: "reboot" | "shutdown") => void;
  onSendCommand: (action: "update" | "reboot" | "shutdown") => void;
  onWake: () => void;
}

function renderOsIcon(os: string) {
  const low = os.toLowerCase();
  if (low.includes("android") || low.includes("ios") || low.includes("iphone") || low.includes("ipad")) {
    return <Smartphone className="w-5 h-5" />;
  }
  if (low.includes("mac")) return <Laptop className="w-5 h-5" />;
  if (low.includes("linux")) return <Server className="w-5 h-5" />;
  return <Monitor className="w-5 h-5" />;
}

function formatLastSeen(ts?: number) {
  if (!ts || ts <= 0) return "";
  const diffSec = Math.max(0, Math.floor(Date.now() / 1000) - ts);
  if (diffSec < 60) return "刚刚活跃";
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前活跃`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前活跃`;
  return `${Math.floor(diffSec / 86400)} 天前活跃`;
}

function metricValueClass(pct: number) {
  if (pct >= 95) return "text-red-400 font-semibold";
  if (pct >= 85) return "text-amber-300 font-semibold";
  return "";
}

export function DeviceCard({
  device: d,
  index,
  mode,
  localDeviceId,
  serverVersion,
  onlineCount,
  previewUrl,
  refreshingPreview,
  menuOpen,
  confirmDelete,
  confirmCommand,
  commandStatus,
  renaming,
  renameText,
  editingMeta,
  metaGroup,
  metaNotes,
  waking,
  wakeStatus,
  onRegisterEl,
  onConnect,
  onRefreshPreview,
  onToggleMenu,
  onStartRename,
  onRenameTextChange,
  onRenameSubmit,
  onStartEditMeta,
  onMetaGroupChange,
  onMetaNotesChange,
  onMetaCancel,
  onMetaSubmit,
  onRequestDelete,
  onConfirmDelete,
  onRequestCommand,
  onSendCommand,
  onWake,
}: DeviceCardProps) {
  const isSelf = d.id === localDeviceId;
  const isMobileDevice = /android|ios|iphone|ipad/i.test(d.os);
  const isMobileController = !d.allow_remote_control && isMobileDevice;
  const isMobileSharing = d.online && d.allow_remote_control && isMobileDevice;
  const blockSelfConnect = mode === "desktop" && isSelf;
  const canConnect = d.online && d.allow_remote_control && !blockSelfConnect;
  const canRemoteManage = d.online && d.allow_remote_control && !isSelf && !isMobileDevice;
  const isOutdated = Boolean(serverVersion && d.version && compareSemver(serverVersion, d.version) > 0);
  const details = [
    d.resolution,
    d.refresh_rate > 0 ? `${d.refresh_rate} Hz` : "",
    ...d.codecs.split(",").map((c) => c.trim()),
  ].filter(Boolean);

  const cpuPct = d.cpu_percent ?? 0;
  const memPct = d.mem_percent ?? 0;
  const hasMetrics = d.online && (cpuPct > 0 || memPct > 0);
  const metricsPill = hasMetrics ? (
    <div className="absolute bottom-1.5 right-1.5 px-2 py-0.5 rounded bg-black/60 text-white/95 font-mono text-[10px] leading-tight backdrop-blur-sm tabular-nums">
      CPU <span className={metricValueClass(cpuPct)}>{cpuPct}%</span>
      {" · 内存 "}
      <span className={metricValueClass(memPct)}>{memPct}%</span>
    </div>
  ) : null;

  return (
    <article
      data-preview-id={d.id}
      ref={(el) => onRegisterEl(d.id, el)}
      style={{ animationDelay: `${Math.min(index, 8) * 35}ms` }}
      className={`animate-card-enter relative h-full bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-lg p-3.5 flex flex-col justify-between gap-3 transition-all duration-200 ${
        canConnect
          ? "hover:border-light-on-surface/25 dark:hover:border-dark-on-surface/25 hover:-translate-y-0.5 hover:shadow-sm"
          : !d.online && !isMobileController
            ? "opacity-75"
            : ""
      }`}
    >
      <div className="flex flex-col gap-2.5">
        {canConnect ? (
          <div
            onClick={() => onConnect(d)}
            className="group relative w-full h-32 rounded-md overflow-hidden border border-light-border dark:border-dark-border bg-light-surface-subtle dark:bg-dark-surface-subtle flex items-center justify-center cursor-pointer"
          >
            {previewUrl ? (
              <img
                src={previewUrl}
                alt={`${d.name} 桌面预览`}
                className="w-full h-full object-cover transition-transform duration-300 group-hover:scale-[1.02] animate-panel-enter"
              />
            ) : (
              <div className="flex items-center gap-2 text-light-muted-text dark:text-dark-muted-text">
                {renderOsIcon(d.os)}
                <span className="text-[11px]">等待预览画面…</span>
              </div>
            )}
            <button
              type="button"
              title="刷新预览画面"
              aria-label="刷新预览画面"
              onClick={(e) => {
                e.stopPropagation();
                onRefreshPreview(d.id);
              }}
              className="absolute top-1.5 right-1.5 p-1.5 rounded-md bg-black/55 text-white/90 hover:bg-black/75 opacity-0 group-hover:opacity-100 transition-opacity backdrop-blur-sm"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${refreshingPreview ? "animate-spin" : ""}`} />
            </button>
            {metricsPill}
          </div>
        ) : (
          <div className="relative w-full h-32 rounded-md overflow-hidden border border-light-border dark:border-dark-border bg-light-surface-subtle dark:bg-dark-surface-subtle flex flex-col items-center justify-center gap-1.5 text-light-muted-text dark:text-dark-muted-text">
            {renderOsIcon(d.os)}
            <span className="text-[11px]">
              {isMobileController
                ? "移动端 · 仅控制端"
                : !d.online
                  ? "设备离线"
                  : !d.allow_remote_control
                    ? "已开启隐私隔离"
                    : "当前本机"}
            </span>
            {metricsPill}
          </div>
        )}

        <header className="flex items-start justify-between gap-2">
          <div className="flex items-start gap-3 min-w-0">
            <div className="w-9 h-9 mt-0.5 shrink-0 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border flex items-center justify-center text-light-on-surface dark:text-dark-on-surface">
              {renderOsIcon(d.os)}
            </div>
            <div className="min-w-0">
              {renaming ? (
                <Input
                  autoFocus
                  value={renameText}
                  onChange={(e) => onRenameTextChange(e.target.value)}
                  onBlur={onRenameSubmit}
                  onKeyDown={(e) => e.key === "Enter" && onRenameSubmit()}
                  className="h-7 px-2 text-[14px] font-semibold"
                />
              ) : (
                <h2
                  className="text-[15px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate"
                  title={d.name}
                >
                  {d.name}
                </h2>
              )}
              <div className="flex flex-wrap items-center gap-1.5 mt-1">
                {isSelf && (
                  <span className="shrink-0 px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text leading-none">
                    本机
                  </span>
                )}
                {d.version &&
                  (() => {
                    const outdated = Boolean(serverVersion) && compareSemver(serverVersion!, d.version) > 0;
                    return (
                      <span
                        title={
                          outdated
                            ? `客户端 v${d.version} 低于服务端 v${serverVersion}，建议连接后在客户端左下角更新`
                            : `客户端版本 v${d.version}`
                        }
                        className={`shrink-0 px-1.5 py-0.5 rounded font-mono text-[10px] leading-none ${
                          outdated
                            ? "bg-warning/15 text-warning-text dark:text-warning"
                            : "bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                        }`}
                      >
                        v{d.version}
                      </span>
                    );
                  })()}
                <span
                  className="text-[12px] text-light-muted-text dark:text-dark-muted-text break-words leading-snug"
                  title={[d.os, d.gpu].filter(Boolean).join(" · ")}
                >
                  {[d.os, d.gpu].filter(Boolean).join(" · ")}
                </span>
              </div>
            </div>
          </div>

          <div className="flex items-center gap-1.5 shrink-0">
            {isMobileController ? (
              <span
                role="status"
                className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text text-[12px] font-medium"
              >
                仅控制端
              </span>
            ) : d.online ? (
              <span
                role="status"
                className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full border text-[12px] font-medium ${
                  d.allow_remote_control
                    ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                    : "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text"
                }`}
              >
                <span className="relative flex w-2 h-2">
                  {d.allow_remote_control && (
                    <span className="absolute inline-flex h-full w-full rounded-full bg-online opacity-60 animate-pulse-ring" />
                  )}
                  <span
                    className={`relative inline-flex w-2 h-2 rounded-full ${
                      d.allow_remote_control ? "bg-online" : "bg-light-muted-text"
                    }`}
                  />
                </span>
                {isMobileSharing ? "共享中" : d.allow_remote_control ? "在线" : "未开启被控"}
              </span>
            ) : (
              <span
                role="status"
                className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text text-[12px] font-medium"
              >
                <span className="w-2 h-2 rounded-full bg-light-muted-text" />
                离线
              </span>
            )}

            <div className="relative" data-device-menu={d.id}>
              <button
                type="button"
                aria-label="设备操作"
                onClick={onToggleMenu}
                className="p-1 rounded hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text"
              >
                <MoreHorizontal className="w-4 h-4" />
              </button>
              {menuOpen && (
                <DropdownMenuContent className="absolute right-0 mt-1 w-40 min-w-0">
                  <DropdownMenuItem onClick={onStartRename} className="justify-start gap-2">
                    <Pencil className="w-3.5 h-3.5" />
                    <span>重命名</span>
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={onStartEditMeta} className="justify-start gap-2">
                    <Tag className="w-3.5 h-3.5" />
                    <span>分组与备注</span>
                  </DropdownMenuItem>
                  {canRemoteManage && (
                    <>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem onClick={() => onSendCommand("update")} className="justify-start gap-2">
                        <Download className="w-3.5 h-3.5" />
                        <span>{isOutdated ? "更新客户端 · 新版" : "远程更新客户端"}</span>
                      </DropdownMenuItem>
                      {confirmCommand === "reboot" ? (
                        <DropdownMenuItem
                          danger
                          onClick={() => onSendCommand("reboot")}
                          className="justify-start gap-2 bg-error-surface dark:bg-hud-danger-bg"
                        >
                          <RotateCw className="w-3.5 h-3.5" />
                          <span>确认重启？</span>
                        </DropdownMenuItem>
                      ) : (
                        <DropdownMenuItem onClick={() => onRequestCommand("reboot")} className="justify-start gap-2">
                          <RotateCw className="w-3.5 h-3.5" />
                          <span>重启设备</span>
                        </DropdownMenuItem>
                      )}
                      {confirmCommand === "shutdown" ? (
                        <DropdownMenuItem
                          danger
                          onClick={() => onSendCommand("shutdown")}
                          className="justify-start gap-2 bg-error-surface dark:bg-hud-danger-bg"
                        >
                          <Power className="w-3.5 h-3.5" />
                          <span>确认关机？</span>
                        </DropdownMenuItem>
                      ) : (
                        <DropdownMenuItem danger onClick={() => onRequestCommand("shutdown")} className="justify-start gap-2">
                          <Power className="w-3.5 h-3.5" />
                          <span>关机</span>
                        </DropdownMenuItem>
                      )}
                    </>
                  )}
                  <DropdownMenuSeparator />
                  {confirmDelete ? (
                    <DropdownMenuItem
                      danger
                      onClick={onConfirmDelete}
                      className="justify-start gap-2 bg-error-surface dark:bg-hud-danger-bg"
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                      <span>确认移除？</span>
                    </DropdownMenuItem>
                  ) : (
                    <DropdownMenuItem danger onClick={onRequestDelete} className="justify-start gap-2">
                      <Trash2 className="w-3.5 h-3.5" />
                      <span>移除设备</span>
                    </DropdownMenuItem>
                  )}
                </DropdownMenuContent>
              )}
            </div>
          </div>
        </header>

        {editingMeta ? (
          <div className="flex flex-col gap-1.5 p-2.5 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[12px]">
            <Input
              placeholder="分组（如：公司、家里、服务器）"
              value={metaGroup}
              onChange={(e) => onMetaGroupChange(e.target.value)}
              className="h-8 text-[12px]"
            />
            <Input
              placeholder="备注说明"
              value={metaNotes}
              onChange={(e) => onMetaNotesChange(e.target.value)}
              className="h-8 text-[12px]"
            />
            <div className="flex justify-end gap-1.5">
              <Button variant="secondary" size="xs" onClick={onMetaCancel}>
                取消
              </Button>
              <Button variant="primary" size="xs" onClick={onMetaSubmit}>
                保存
              </Button>
            </div>
          </div>
        ) : d.group_name || d.notes ? (
          <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-light-muted-text dark:text-dark-muted-text">
            {d.group_name && (
              <span className="px-1.5 py-0.5 rounded bg-online/10 text-online font-medium">{d.group_name}</span>
            )}
            {d.notes && (
              <span className="truncate" title={d.notes}>
                {d.notes}
              </span>
            )}
          </div>
        ) : null}

        <div className="flex flex-wrap gap-1.5">
          {details.map((c) => (
            <span
              key={c}
              className="px-2 py-1 rounded-sm bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-on-surface-subtle dark:text-dark-on-surface-subtle font-mono text-[12px]"
            >
              {c}
            </span>
          ))}
        </div>
      </div>

      <footer className="pt-4 border-t border-light-border dark:border-dark-border flex flex-col gap-1.5">
        {commandStatus && (
          <div className="text-[11px] text-center text-emerald-text dark:text-online font-medium">
            {commandStatus}
          </div>
        )}
        {canConnect ? (
          <Button variant="primary" size="md" className="w-full" onClick={() => onConnect(d)}>
            {isMobileSharing ? "观看屏幕" : mode === "web" ? "网页直连" : "连接"}
          </Button>
        ) : !d.online && !blockSelfConnect && d.mac_address && onlineCount > 0 ? (
          <div className="flex items-center gap-2">
            <span className="flex-1 truncate text-[12px] text-light-muted-text dark:text-dark-muted-text">
              {wakeStatus ||
                (formatLastSeen(d.last_seen_at) ? `离线 · ${formatLastSeen(d.last_seen_at)}` : "设备离线")}
            </span>
            <Button
              variant="secondary"
              size="sm"
              className="shrink-0"
              disabled={waking}
              onClick={onWake}
              title={`通过同局域网在线设备向 ${d.mac_address} 发送 Wake-on-LAN 唤醒包`}
            >
              <Power className="w-3.5 h-3.5" />
              {waking ? "唤醒中..." : "唤醒开机"}
            </Button>
          </div>
        ) : (
          <Button variant="secondary" size="md" className="w-full" disabled>
            {isMobileController
              ? formatLastSeen(d.last_seen_at)
                ? `仅控制端 · ${formatLastSeen(d.last_seen_at)}`
                : "移动端 · 仅控制端"
              : blockSelfConnect
                ? "当前本机（不可自连）"
                : !d.online
                  ? formatLastSeen(d.last_seen_at)
                    ? `离线 · ${formatLastSeen(d.last_seen_at)}`
                    : "设备离线"
                  : "该设备禁止被控"}
          </Button>
        )}
      </footer>
    </article>
  );
}
