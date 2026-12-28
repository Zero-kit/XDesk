import { ArrowLeftRight, ChevronDown, Eye, MonitorPlay, Star } from "lucide-react";
import type { HeadlessMode } from "../../lib/toolWindow";
import { DeviceDetailsDialog, deviceVersionLabel } from "./DeviceDialog";
import { DeviceOsIcon } from "./DeviceOsIcon";
import { formatOsName, isMobileOs } from "../../lib/deviceOs";
import { tr } from "../../i18n/index.ts";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import type { PreviewState } from "../../hooks/useDevicePreviews";
import {
  Download,
  FolderOpen,
  Info,
  PanelsTopLeft,
  MoreHorizontal,
  ShieldCheck,
  Pencil,
  Power,
  RefreshCw,
  RotateCw,
  SlidersHorizontal,
  Tag,
  Terminal,
  Trash2,
} from "lucide-react";
import type { Device, DeviceUpdatePolicy } from "../../lib/api";
import { ClientMode } from "../../lib/platform";
import { compareSemver } from "../../lib/updater";
import { UpdateTaskBadge } from "./UpdateTaskBadge";
import { canScheduleUpdate } from "./updateTaskActions";
import { Badge, Button, DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, Input } from "../ui";

const DeviceUpdatePolicyDialog = lazy(() => import("./DeviceUpdatePolicyDialog")
  .then(module => ({ default: module.DeviceUpdatePolicyDialog })));

interface DeviceCardProps {
  device: Device;
  index: number;
  mode: ClientMode;
  localDeviceId: string;
  serverVersion?: string;
  onlineCount: number;
  forwardingCount?: number;
  menuOpen: boolean;
  commandStatus?: { text: string; error?: boolean };
  renaming: boolean;
  renameText: string;
  editingMeta: boolean;
  metaGroup: string;
  metaNotes: string;
  waking: boolean;
  policy?: DeviceUpdatePolicy;
  policyMessage: string;
  onRegisterEl: (id: string, el: HTMLElement, notify: (state: PreviewState) => void) => () => void;
  favorite?: boolean;
  onToggleFavorite?: () => void;
  onConnect: (device: Device, viewOnly?: boolean) => void;
  onOpenTool: (device: Device, tool: HeadlessMode) => void;
  onRefreshPreview: (id: string) => void;
  onMenuChange: (open: boolean) => void;
  onStartRename: () => void;
  onRenameTextChange: (v: string) => void;
  onRenameCancel: () => void;
  onRenameSubmit: () => void;
  onStartEditMeta: () => void;
  onMetaGroupChange: (v: string) => void;
  onMetaNotesChange: (v: string) => void;
  onMetaCancel: () => void;
  onMetaSubmit: () => void;
  onRequestDelete: () => void;
  onRequestCommand: (action: "update" | "reboot" | "shutdown") => void;
  onWake: () => void;
}

function formatLastSeen(ts?: number) {
  if (!ts || ts <= 0) return "";
  const diffSec = Math.max(0, Math.floor(Date.now() / 1000) - ts);
  if (diffSec < 60) return tr("activeJustNow");
  if (diffSec < 3600) return tr("activeMinAgo", Math.floor(diffSec / 60));
  if (diffSec < 86400) return tr("activeHAgo", Math.floor(diffSec / 3600));
  return tr("activeDAgo", Math.floor(diffSec / 86400));
}

function metricValueClass(pct: number) {
  if (pct >= 95) return "text-hud-danger font-semibold";
  if (pct >= 85) return "text-warning font-semibold";
  return "";
}

export function DeviceCard({
  device: d,
  index,
  mode,
  localDeviceId,
  serverVersion,
  onlineCount,
  forwardingCount = 0,
  menuOpen,
  commandStatus,
  renaming,
  renameText,
  editingMeta,
  metaGroup,
  metaNotes,
  waking,
  policy,
  policyMessage,
  onRegisterEl,
  favorite,
  onToggleFavorite,
  onConnect,
  onOpenTool,
  onRefreshPreview,
  onMenuChange,
  onStartRename,
  onRenameTextChange,
  onRenameCancel,
  onRenameSubmit,
  onStartEditMeta,
  onMetaGroupChange,
  onMetaNotesChange,
  onMetaCancel,
  onMetaSubmit,
  onRequestDelete,
  onRequestCommand,
  onWake,
}: DeviceCardProps) {
  const primaryButton = useRef<HTMLButtonElement>(null);
  const [connectOffset, setConnectOffset] = useState(0);
  const [detailsOpen, setDetailsOpen] = useState(false);
  const [updatePolicyOpen, setUpdatePolicyOpen] = useState(false);
  const isSelf = d.id === localDeviceId;
  const isMobileDevice = isMobileOs(d.os);
  const systemLabel = [formatOsName(d.os), d.gpu].filter(Boolean).join(" · ");
  const isMobileSharing = d.online && d.allow_remote_control && isMobileDevice;
  const isMobileController = isMobileDevice && !isMobileSharing;
  const controllerOnline = isMobileController && d.controller_online === true;
  const statusActive = controllerOnline || (d.online && d.allow_remote_control);
  const statusLabel = isMobileSharing ? tr("sharing")
    : isMobileController ? tr(controllerOnline ? "online" : "offline")
    : d.online ? tr(d.allow_remote_control ? "online" : "hostingDisabled")
    : tr("offline");
  const blockSelfConnect = mode === "desktop" && isSelf;
  const connectionLabel = isMobileSharing ? tr("watchScreen") : tr("connectLabel");
  const canConnect = d.online && d.allow_remote_control && !blockSelfConnect;
  const canPreview = canConnect && !isMobileDevice && d.privacy_active === false;
  const article = useRef<HTMLElement>(null);
  const [{ url: previewUrl, refreshing: refreshingPreview }, setPreview] = useState<PreviewState>({});
  useEffect(() => {
    if (canPreview && article.current) return onRegisterEl(d.id, article.current, setPreview);
    setPreview(prev => prev.url !== undefined || prev.refreshing ? {} : prev);
  }, [canPreview, d.id, onRegisterEl]);
  const canManageForwarding = mode === "desktop" && !isSelf && !isMobileDevice;
  const canRemoteManage = d.online && d.allow_remote_control && !isSelf && !isMobileDevice;
  const version = deviceVersionLabel(d.version);
  const isOutdated = Boolean(serverVersion && version && compareSemver(serverVersion, version) > 0);
  const displayDetails = [d.resolution, d.refresh_rate > 0 ? `${d.refresh_rate} Hz` : ""].filter(Boolean);
  const details = [
    ...displayDetails,
    d.codecs
      .split(",")
      .map((c) => c.trim())
      .filter(Boolean)
      .join(" / "),
  ].filter(Boolean);

  const secondaryInfo = displayDetails.join(" · ") || details.join(" · ");
  const showForwarding = canManageForwarding && forwardingCount > 0;
  const cpuPct = d.cpu_percent;
  const memPct = d.mem_percent;
  const hasMetrics = d.online && (cpuPct != null || memPct != null);
  const metricsPill = hasMetrics ? (
    <div className="pointer-events-none absolute bottom-1.5 right-1.5 px-2 py-0.5 rounded-full bg-black/60 text-white/95 font-mono text-[10px] leading-tight backdrop-blur-sm tabular-nums">
      CPU {cpuPct == null ? "—" : <span className={metricValueClass(cpuPct)}>{cpuPct}%</span>}
      {tr("ramSeparator")}
      {memPct == null ? "—" : <span className={metricValueClass(memPct)}>{memPct}%</span>}
    </div>
  ) : null;

  return (
    <article
      data-preview-id={d.id}
      ref={article}
      style={{ animationDelay: `${Math.min(index, 4) * 12}ms` }}
      className={`animate-card-enter relative min-w-0 h-full bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-lg p-3.5 flex flex-col justify-between gap-3 transition-[border-color,transform,box-shadow] duration-150 ${
        menuOpen ? "z-30" : ""
      } ${
        canConnect && !menuOpen
          ? "hover:border-light-on-surface/25 dark:hover:border-dark-on-surface/25 hover:-translate-y-0.5 hover:shadow-sm"
          : !d.online && !isMobileController
            ? "opacity-75"
            : ""
      }`}
    >
      <div className="flex flex-col gap-2.5">
        {canConnect ? (
          <div className="group relative w-full h-32 rounded-md overflow-hidden border border-light-border dark:border-dark-border bg-light-surface-subtle dark:bg-dark-surface-subtle">
            <button type="button" onClick={() => onConnect(d, isMobileSharing)}
              aria-label={connectionLabel + " · " + d.name}
              className="relative flex size-full items-center justify-center rounded-md focus-visible:after:absolute focus-visible:after:inset-0 focus-visible:after:rounded-md focus-visible:after:ring-2 focus-visible:after:ring-inset focus-visible:after:ring-ring">
              {isMobileSharing ? (
                <span className="flex items-center gap-2 text-xs text-light-muted-text dark:text-dark-muted-text">
                  <DeviceOsIcon os={d.os} />
                  {tr("sharing")}
                </span>
              ) : d.privacy_active !== false ? (
                <span className="inline-flex items-center gap-2 text-xs text-muted-foreground">
                  <ShieldCheck aria-hidden className="size-4" />
                  {tr("previewPrivate")}
                </span>
              ) : previewUrl ? (
                <img
                  src={previewUrl}
                  alt={tr("desktopPreview", d.name)}
                  decoding="async"
                  className="w-full h-full object-cover transition-transform duration-300 group-hover:scale-[1.02] animate-panel-enter"
                />
              ) : (
                <span className="flex items-center gap-2 text-light-muted-text dark:text-dark-muted-text">
                  <DeviceOsIcon os={d.os} />
                  <span className="text-[11px]">{tr(previewUrl === null && !refreshingPreview ? "previewUnavailable" : "waitingForPreview")}</span>
                </span>
              )}
            </button>
            {canPreview && <button
              type="button"
              data-tip={tr("refreshPreview")}
              aria-label={tr("refreshPreview")}
              aria-busy={refreshingPreview}
              disabled={refreshingPreview}
              onClick={() => onRefreshPreview(d.id)}
              className="absolute top-1.5 right-1.5 rounded-md bg-black/55 p-1.5 text-white/90 hover:bg-black/75 preview-refresh transition-opacity backdrop-blur-sm"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${refreshingPreview ? "animate-spin" : ""}`} />
            </button>}
            <div aria-hidden="true" className="pointer-events-none absolute inset-0 rounded-md ring-1 ring-inset ring-black/[0.06] dark:ring-white/[0.08]" />
            {metricsPill}
          </div>
        ) : (
          <div className="relative w-full h-32 rounded-md overflow-hidden border border-light-border dark:border-dark-border bg-light-surface-subtle dark:bg-dark-surface-subtle flex flex-col items-center justify-center gap-1.5 text-light-muted-text dark:text-dark-muted-text">
            <DeviceOsIcon os={d.os} />
            {!isMobileController && (
              <span className="text-[11px]">
                {!d.online ? tr("deviceOffline") : !d.allow_remote_control ? tr("remoteAccessDisabled") : tr("thisDeviceLabel")}
              </span>
            )}
            {metricsPill}
          </div>
        )}

        <header className="flex items-start justify-between gap-2">
          <div className="flex flex-1 items-start gap-2 min-w-0">
            <div className="w-9 h-9 mt-0.5 shrink-0 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border flex items-center justify-center text-light-on-surface dark:text-dark-on-surface">
              <DeviceOsIcon os={d.os} />
            </div>
            <div className="device-heading min-w-0 flex-1">
              <div className="flex min-h-6 items-center gap-1.5">
                {renaming ? (
                  <Input
                    autoFocus
                    value={renameText}
                    onChange={(e) => onRenameTextChange(e.target.value)}
                    onBlur={(e) => {
                      if (!e.currentTarget.dataset.cancel) onRenameSubmit();
                    }}
                    onKeyDown={(e) => {
                      if (e.nativeEvent.isComposing) return;
                      if (e.key === "Enter") e.currentTarget.blur();
                      if (e.key === "Escape") {
                        e.currentTarget.dataset.cancel = "1";
                        onRenameCancel();
                      }
                    }}
                    aria-label={tr("rename")}
                    className="h-7 px-2 py-0 text-[14px] font-semibold focus-visible:!shadow-none focus-visible:border-light-primary dark:focus-visible:border-dark-primary"
                  />
                ) : (
                  <h2 className="flex min-w-0 items-center gap-1 text-[15px] font-semibold text-light-on-surface dark:text-dark-on-surface">
                    <button type="button" onClick={() => setDetailsOpen(true)}
                      className="truncate rounded-sm text-left hover:underline underline-offset-4"
                      aria-label={`${tr("deviceDetails")} · ${d.name}`} data-tip={d.name} data-tip-truncate>
                      {d.name}
                    </button>
                    {favorite && <Star role="img" aria-label={tr("starredDevice")} className="size-3 shrink-0 fill-current text-warning" />}
                  </h2>
                )}
              </div>
              <div className="flex h-5 items-center gap-1.5">
                {isSelf && (
                  <span className="shrink-0 px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text leading-none">
                    {tr("thisDevice")}
                  </span>
                )}
                <span
                  className="text-[12px] text-light-muted-text dark:text-dark-muted-text truncate leading-snug"
                  data-tip={systemLabel} data-tip-truncate
                >
                  {systemLabel}
                </span>
              </div>
            </div>
          </div>

          <div className="flex items-center gap-1.5 shrink-0">
            <span
              role="status"
              className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full border text-[12px] font-medium ${
                statusActive
                  ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                  : "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text"
              }`}
            >
              <span className="relative flex w-2 h-2">
                {statusActive && (
                  <span className="absolute inline-flex h-full w-full rounded-full bg-online opacity-60 animate-pulse-ring" />
                )}
                <span
                  className={`relative inline-flex w-2 h-2 rounded-full ${
                    statusActive ? "bg-online" : "bg-light-muted-text"
                  }`}
                />
              </span>
              {statusLabel}
            </span>

            <DropdownMenu open={menuOpen} onOpenChange={onMenuChange}>
              <DropdownMenuTrigger asChild>
                <button
                  type="button"
                  aria-label={tr("deviceActions")} data-tip={tr("deviceActions")}
                  className="p-1 rounded-md hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text"
                >
                  <MoreHorizontal className="w-4 h-4 dark:text-dark-muted-text" />
                </button>
              </DropdownMenuTrigger>
              <DropdownMenuContent className="w-44 min-w-0 shadow-lg [&>[role=menuitem]]:justify-start [&>[role=menuitem]]:gap-2.5">
                <small className="block px-2 pt-1 pb-0.5 opacity-60">{tr("device")}</small>
                {onToggleFavorite && <DropdownMenuItem onClick={onToggleFavorite}>
                  <Star className={`w-3.5 h-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text ${favorite ? "fill-current" : ""}`} />
                  <span>{tr(favorite ? "unstarDevice" : "starDevice")}</span>
                </DropdownMenuItem>}
                <DropdownMenuItem onClick={() => setDetailsOpen(true)}>
                  <Info className="size-3.5 shrink-0 text-muted-foreground" />
                  <span>{tr("deviceDetails")}</span>
                </DropdownMenuItem>
                <DropdownMenuItem onClick={onStartRename}>
                  <Pencil className="w-3.5 h-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                  <span>{tr("rename")}</span>
                </DropdownMenuItem>
                <DropdownMenuItem onClick={onStartEditMeta}>
                  <Tag className="w-3.5 h-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                  <span>{tr("groupNotes")}</span>
                </DropdownMenuItem>
                {((canConnect && !isMobileDevice) || canManageForwarding) && (
                  <>
                    <DropdownMenuSeparator />
                    <small className="block px-2 pt-1 pb-0.5 opacity-60">{tr("deviceTools")}</small>
                  </>
                )}
                {canConnect && !isMobileDevice && (
                  <DropdownMenuItem
                    onClick={() => {
                      onOpenTool(d, "workspace");
                    }}
                  >
                    <PanelsTopLeft className="w-3.5 h-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                    <span data-tip={tr("workspaceHint")}>{tr("displaysApps")}</span>
                  </DropdownMenuItem>
                )}
                {canManageForwarding && (
                  <DropdownMenuItem onClick={() => { onOpenTool(d, "port_forward"); }}>
                    <ArrowLeftRight className="size-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                    <span>{tr("portForward")}</span>
                  </DropdownMenuItem>
                )}
                <DropdownMenuSeparator />
                <small className="block px-2 pt-1 pb-0.5 opacity-60">{tr("maintenance")}</small>
                <DropdownMenuItem onClick={() => { setUpdatePolicyOpen(true); }}>
                  <SlidersHorizontal className="w-3.5 h-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                  <span>{tr("updateChannel")}</span>
                </DropdownMenuItem>
                {canRemoteManage && (
                  <DropdownMenuItem onClick={() => {
                    if (canScheduleUpdate(policy?.latest_update_task_status)) onRequestCommand("update");
                    else setUpdatePolicyOpen(true);
                  }}>
                    <Download className="w-3.5 h-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                    <span>{tr("remoteUpdate")}</span>
                  </DropdownMenuItem>
                )}
                <DropdownMenuSeparator />
                <small className="block px-2 pt-1 pb-0.5 opacity-60">{tr("dangerZone")}</small>
                {canRemoteManage && (
                  <>
                    <DropdownMenuItem danger onClick={() => onRequestCommand("reboot")}>
                      <RotateCw className="w-3.5 h-3.5 shrink-0" />
                      {tr("restart")}
                    </DropdownMenuItem>
                    <DropdownMenuItem danger onClick={() => onRequestCommand("shutdown")}>
                      <Power className="w-3.5 h-3.5 shrink-0" />
                      {tr("shutDown")}
                    </DropdownMenuItem>
                  </>
                )}
                <DropdownMenuItem danger onClick={onRequestDelete}>
                  <Trash2 className="w-3.5 h-3.5 shrink-0" />
                  {tr("removeDevice")}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </header>

        {(version || secondaryInfo || showForwarding) && (
          <div className="flex min-h-[18px] flex-wrap items-center gap-x-2 gap-y-1">
            {version && (
              <Badge tone={isOutdated ? "warning" : "neutral"} className="min-w-0 max-w-full rounded px-1.5 py-0 font-mono"
                data-tip={isOutdated ? tr("clientOutdated", version, deviceVersionLabel(serverVersion)) : `${tr("deviceVersion")} · ${version}`}>
                <span className="truncate">{version}</span>
              </Badge>
            )}
            {secondaryInfo && (
              <p className="min-w-0 flex-auto truncate font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text"
                data-tip={[systemLabel, ...details].filter(Boolean).join(" · ")}>
                {secondaryInfo}
              </p>
            )}
            {showForwarding && (
              <button type="button" onClick={() => onOpenTool(d, "port_forward")}
                className="ml-auto inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-full border border-light-border px-2 py-0.5 text-[11px] text-light-muted-text hover:bg-light-surface-subtle dark:border-dark-border dark:text-dark-muted-text dark:hover:bg-dark-surface-subtle">
                <ArrowLeftRight aria-hidden="true" className="size-3" />
                {tr("forwardListeningCount", forwardingCount)}
              </button>
            )}
          </div>
        )}

        {policy?.latest_update_task_status && (
          <button type="button" onClick={() => setUpdatePolicyOpen(true)}
            data-tip={tr("updateChannel")} aria-label={tr(`updateTask_${policy.latest_update_task_status}`)}
            className="w-fit max-w-full text-left hover:underline">
            <UpdateTaskBadge status={policy.latest_update_task_status} version={policy.latest_update_task_version} />
          </button>
        )}

        {editingMeta ? (
          <div
            className="flex flex-col gap-1.5 p-2.5 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[12px]"
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing || e.repeat) return;
              if (e.key === "Escape") {
                e.preventDefault();
                onMetaCancel();
              } else if (e.key === "Enter" && e.target instanceof HTMLInputElement) {
                e.preventDefault();
                onMetaSubmit();
              }
            }}
          >
            <Input
              autoFocus
              aria-label={tr("groupPlaceholder")}
              placeholder={tr("groupPlaceholder")}
              value={metaGroup}
              onChange={(e) => onMetaGroupChange(e.target.value)}
              className="h-8 text-[12px]"
            />
            <Input
              aria-label={tr("notes")}
              placeholder={tr("notes")}
              value={metaNotes}
              onChange={(e) => onMetaNotesChange(e.target.value)}
              className="h-8 text-[12px]"
            />
            <div className="flex justify-end gap-1.5">
              <Button variant="secondary" size="xs" onClick={onMetaCancel}>
                {tr("cancel")}
              </Button>
              <Button variant="primary" size="xs" onClick={onMetaSubmit}>
                {tr("save")}
              </Button>
            </div>
          </div>
        ) : d.group_name || d.notes ? (
          <div className="flex items-center gap-1.5 text-[11px] text-light-muted-text dark:text-dark-muted-text">
            {d.group_name && (
              <span
                data-tip={d.group_name} data-tip-truncate
                className="truncate max-w-[55%] shrink-0 px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle font-medium"
              >
                {d.group_name}
              </span>
            )}
            {d.notes && (
              <span className="truncate" data-tip={d.notes} data-tip-truncate>
                {d.notes}
              </span>
            )}
          </div>
        ) : null}
        {commandStatus && (
          <div
            role={commandStatus.error ? "alert" : "status"}
            className={`break-words text-[11px] text-center font-medium ${
              commandStatus.error
                ? "text-error-text dark:text-hud-danger"
                : "text-emerald-text dark:text-online"
            }`}
          >
            {commandStatus.text}
          </div>
        )}
      </div>

      <footer className="device-actions pt-4 border-t border-light-border dark:border-dark-border">
        {canConnect ? (
          <div className="flex items-center gap-1.5">
            <div className="relative flex min-w-0 flex-1 items-stretch">
              <Button ref={primaryButton} variant="primary" size="md" className={isMobileDevice ? "min-w-0 flex-1" : "min-w-0 flex-1 rounded-r-none"} onClick={() => onConnect(d, isMobileSharing)}>
                <span className="truncate" data-tip={connectionLabel} data-tip-truncate>{connectionLabel}</span>
              </Button>
              {!isMobileDevice && (
                <DropdownMenu onOpenChange={open => {
                  if (open) setConnectOffset(-(primaryButton.current?.getBoundingClientRect().width ?? 0));
                }}>
                  <DropdownMenuTrigger asChild>
                    <Button
                      variant="primary"
                      size="md"
                      className="device-connect-menu rounded-l-none border-l border-l-light-on-primary/20 dark:border-l-dark-on-primary/20 px-2"
                      aria-label={tr("connectionMode")}
                      data-tip={tr("connectionMode")}
                    >
                      <ChevronDown className="size-4" />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="start" alignOffset={connectOffset}
                    className="w-[min(220px,calc(100vw_-_16px))] [&>[role=menuitem]]:justify-start [&>[role=menuitem]]:gap-2.5"
                  >
                    <DropdownMenuItem onClick={() => onConnect(d)}>
                      <span className="grid size-7 shrink-0 place-items-center rounded-md bg-light-surface-subtle text-light-on-surface dark:bg-dark-surface-subtle dark:text-dark-on-surface" aria-hidden="true">
                        <MonitorPlay className="size-4" />
                      </span>
                      <span className="flex flex-col">
                        <span className="font-semibold">{tr("controlMode")}</span>
                        <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text">{tr("connectControlDescription")}</span>
                      </span>
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => onConnect(d, true)}>
                      <span className="grid size-7 shrink-0 place-items-center rounded-md bg-emerald-surface text-emerald-text dark:bg-online/15 dark:text-online" aria-hidden="true">
                        <Eye className="size-4" />
                      </span>
                      <span className="flex flex-col">
                        <span className="font-semibold">{tr("viewOnly")}</span>
                        <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text">{tr("connectViewOnlyDescription")}</span>
                      </span>
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              )}
            </div>
            {!isMobileDevice && (
              <>
                <Button
                  variant="secondary"
                  size="md"
                  className="px-2.5"
                  aria-label={tr("fileManager")}
                  onClick={() => onOpenTool(d, "files")}
                >
                  <FolderOpen className="w-4 h-4" />
                  {tr("files")}
                </Button>
                <Button
                  variant="secondary"
                  size="md"
                  className="px-2.5"
                  aria-label={tr("remoteTerminal")}
                  onClick={() => onOpenTool(d, "terminal")}
                >
                  <Terminal className="w-4 h-4" />
                  {tr("terminal")}
                </Button>
              </>
            )}
          </div>
        ) : !isMobileDevice && !d.online && !blockSelfConnect && d.mac_address && onlineCount > 0 ? (
          <div className="flex items-center gap-2">
            <span className="flex-1 truncate text-[12px] text-light-muted-text dark:text-dark-muted-text">
              {formatLastSeen(d.last_seen_at) ? tr("offlineLabel", formatLastSeen(d.last_seen_at)) : tr("deviceOffline")}
            </span>
            <Button
              variant="secondary"
              size="md"
              className="shrink-0"
              disabled={waking}
              onClick={onWake}
              data-tip={tr("wakeViaLan", d.mac_address)}
            >
              <Power className="w-3.5 h-3.5" />
              {waking ? tr("waking") : tr("wakeUp")}
            </Button>
          </div>
        ) : (
          <Button variant="secondary" size="md" className="min-h-9 h-auto w-full whitespace-normal py-1" disabled>
            {isMobileController
              ? !controllerOnline && formatLastSeen(d.last_seen_at)
                ? tr("clientOnlyLabel", formatLastSeen(d.last_seen_at))
                : tr("mobileClientOnly")
              : blockSelfConnect
                ? tr("selfConnectionBlocked")
                : !d.online
                  ? formatLastSeen(d.last_seen_at)
                    ? tr("offlineLabel", formatLastSeen(d.last_seen_at))
                    : tr("deviceOffline")
                  : tr("deviceAccessDenied")}
          </Button>
        )}
      </footer>
      {detailsOpen && <DeviceDetailsDialog device={d} onClose={() => setDetailsOpen(false)} />}
      {updatePolicyOpen && (
        <Suspense fallback={null}>
          <DeviceUpdatePolicyDialog key={policy?.device_id ?? "unavailable"} name={d.name} version={d.version}
            policy={policy} unavailableReason={policyMessage} onClose={() => setUpdatePolicyOpen(false)} />
        </Suspense>
      )}
    </article>
  );
}
