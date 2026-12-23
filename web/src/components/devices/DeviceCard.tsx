import { UpdatePolicyContext } from "../../hooks/useUpdatePolicies";
import { ChevronDown, Eye, MonitorPlay, Star } from "lucide-react";
import type { HeadlessMode } from "../../lib/toolWindow";
import { DeviceOsIcon } from "./DeviceOsIcon";
import { formatOsName, isMobileOs } from "../../lib/deviceOs";
import { tr } from "../../i18n/index.ts";
import { lazy, Suspense, useContext, useEffect, useRef, useState, type RefObject } from "react";
import { createPortal } from "react-dom";
import { useMenuPlacement } from "../../hooks/useMenuPlacement";
import {
  Download,
  FolderOpen,
  PanelsTopLeft,
  MoreHorizontal,
  Pencil,
  Power,
  RefreshCw,
  RotateCw,
  SlidersHorizontal,
  Tag,
  Terminal,
  Trash2,
} from "lucide-react";
import { Device } from "../../lib/api";
import { ClientMode } from "../../lib/platform";
import { compareSemver } from "../../lib/updater";
import { Button, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, Input } from "../ui";

const DeviceUpdatePolicyDialog = lazy(() => import("./DeviceUpdatePolicyDialog")
  .then(module => ({ default: module.DeviceUpdatePolicyDialog })));

function useDeviceMenuKeyboard(
  open: boolean,
  panel: RefObject<HTMLDivElement>,
  trigger: RefObject<HTMLButtonElement>,
  onClose: () => void,
) {
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  useEffect(() => {
    const menu = panel.current;
    if (!open || !menu) return;

    const items = () => Array.from(menu.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not([disabled])'));
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape" || event.key === "Tab") {
        trigger.current?.focus({ preventScroll: true });
        if (event.key === "Tab") closeRef.current();
        return;
      }
      if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
      const options = items();
      if (!options.length) return;
      const current = options.findIndex(item => item === document.activeElement);
      const last = options.length - 1;
      const next = event.key === "Home" ? 0
        : event.key === "End" ? last
        : event.key === "ArrowDown" ? (current + 1) % options.length
        : current <= 0 ? last : current - 1;
      event.preventDefault();
      event.stopPropagation();
      options[next].focus();
    };
    items()[0]?.focus({ preventScroll: true });
    menu.addEventListener("keydown", onKeyDown);
    return () => menu.removeEventListener("keydown", onKeyDown);
  }, [open, panel, trigger]);
}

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
  commandStatus?: { text: string; error?: boolean };
  renaming: boolean;
  renameText: string;
  editingMeta: boolean;
  metaGroup: string;
  metaNotes: string;
  waking: boolean;
  wakeStatus?: string;
  onRegisterEl: (id: string, el: HTMLElement | null) => void;
  favorite?: boolean;
  onToggleFavorite?: () => void;
  onConnect: (device: Device, viewOnly?: boolean) => void;
  onOpenTool: (device: Device, tool: HeadlessMode) => void;
  onRefreshPreview: (id: string) => void;
  onToggleMenu: () => void;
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
  commandStatus,
  renaming,
  renameText,
  editingMeta,
  metaGroup,
  metaNotes,
  waking,
  wakeStatus,
  onRegisterEl,
  favorite,
  onToggleFavorite,
  onConnect,
  onOpenTool,
  onRefreshPreview,
  onToggleMenu,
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
  const [updatePolicyOpen, setUpdatePolicyOpen] = useState(false);
  const policies = useContext(UpdatePolicyContext);
  const policy = policies?.loadError ? undefined : policies?.snapshot?.devices.find(device => device.device_id === d.id);
  const policyMessage = policies?.loadError ?? (policies?.snapshot ? "updatePolicyMissing" : "updatePolicyLoading");
  const [connectMenuOpen, setConnectMenuOpen] = useState(false);
  const anchor = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const connectAnchor = useRef<HTMLDivElement>(null);
  const connectPanel = useRef<HTMLDivElement>(null);
  const connectTrigger = useRef<HTMLButtonElement>(null);
  useMenuPlacement(menuOpen, anchor, panel);
  useMenuPlacement(connectMenuOpen, connectAnchor, connectPanel);
  useEffect(() => {
    if (!connectMenuOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (target && (connectAnchor.current?.contains(target) || connectPanel.current?.contains(target))) return;
      setConnectMenuOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setConnectMenuOpen(false);
        connectTrigger.current?.focus();
      }
    };
    window.addEventListener("pointerdown", onPointerDown, true);
    window.addEventListener("keydown", onKeyDown, true);
    return () => {
      window.removeEventListener("pointerdown", onPointerDown, true);
      window.removeEventListener("keydown", onKeyDown, true);
    };
  }, [connectMenuOpen]);
  useDeviceMenuKeyboard(menuOpen, panel, anchor, onToggleMenu);
  useDeviceMenuKeyboard(connectMenuOpen, connectPanel, connectTrigger, () => setConnectMenuOpen(false));
  const isSelf = d.id === localDeviceId;
  const isMobileDevice = isMobileOs(d.os);
  const systemLabel = [formatOsName(d.os), d.gpu].filter(Boolean).join(" · ");
  const isMobileController = !d.allow_remote_control && isMobileDevice;
  const isMobileSharing = d.online && d.allow_remote_control && isMobileDevice;
  const blockSelfConnect = mode === "desktop" && isSelf;
  const connectionLabel = isMobileSharing ? tr("watchScreen") : mode === "web" ? tr("connectViaWeb") : tr("connectLabel");
  const canConnect = d.online && d.allow_remote_control && !blockSelfConnect;
  const canRemoteManage = d.online && d.allow_remote_control && !isSelf && !isMobileDevice;
  const isOutdated = Boolean(serverVersion && d.version && compareSemver(serverVersion, d.version) > 0);
  const details = [
    d.resolution,
    d.refresh_rate > 0 ? `${d.refresh_rate} Hz` : "",
    d.codecs
      .split(",")
      .map((c) => c.trim())
      .filter(Boolean)
      .join(" / "),
  ].filter(Boolean);

  const cpuPct = d.cpu_percent;
  const memPct = d.mem_percent;
  const hasMetrics = d.online && (cpuPct != null || memPct != null);
  const metricsPill = hasMetrics ? (
    <div className="absolute bottom-1.5 right-1.5 px-2 py-0.5 rounded-full bg-black/60 text-white/95 font-mono text-[10px] leading-tight backdrop-blur-sm tabular-nums">
      CPU {cpuPct == null ? "—" : <span className={metricValueClass(cpuPct)}>{cpuPct}%</span>}
      {tr("ramSeparator")}
      {memPct == null ? "—" : <span className={metricValueClass(memPct)}>{memPct}%</span>}
    </div>
  ) : null;

  return (
    <article
      data-preview-id={d.id}
      ref={(el) => onRegisterEl(d.id, el)}
      style={{ animationDelay: `${Math.min(index, 8) * 35}ms` }}
      className={`animate-card-enter relative min-w-0 h-full bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-lg p-3.5 flex flex-col justify-between gap-3 transition-all duration-200 ${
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
          <div
            onClick={() => onConnect(d)}
            className="group relative w-full h-32 rounded-md overflow-hidden border border-light-border dark:border-dark-border bg-light-surface-subtle dark:bg-dark-surface-subtle flex items-center justify-center cursor-pointer"
          >
            {previewUrl ? (
              <img
                src={previewUrl}
                alt={tr("desktopPreview", d.name)}
                className="w-full h-full object-cover transition-transform duration-300 group-hover:scale-[1.02] animate-panel-enter"
              />
            ) : (
              <div className="flex items-center gap-2 text-light-muted-text dark:text-dark-muted-text">
                <DeviceOsIcon os={d.os} />
                <span className="text-[11px]">{tr("waitingForPreview")}</span>
              </div>
            )}
            <button
              type="button"
              data-tip={tr("refreshPreview")}
              aria-label={tr("refreshPreview")}
              onClick={(e) => {
                e.stopPropagation();
                onRefreshPreview(d.id);
              }}
              className="absolute top-1.5 right-1.5 p-1.5 rounded-md bg-black/55 text-white/90 hover:bg-black/75 preview-refresh transition-opacity backdrop-blur-sm"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${refreshingPreview ? "animate-spin" : ""}`} />
            </button>
            <div aria-hidden="true" className="pointer-events-none absolute inset-0 rounded-md ring-1 ring-inset ring-black/[0.06] dark:ring-white/[0.08]" />
            {metricsPill}
          </div>
        ) : (
          <div className="relative w-full h-32 rounded-md overflow-hidden border border-light-border dark:border-dark-border bg-light-surface-subtle dark:bg-dark-surface-subtle flex flex-col items-center justify-center gap-1.5 text-light-muted-text dark:text-dark-muted-text">
            <DeviceOsIcon os={d.os} />
            <span className="text-[11px]">
              {isMobileController
                ? tr("mobileClientOnly")
                : !d.online
                  ? tr("deviceOffline")
                  : !d.allow_remote_control
                    ? tr("privacyModeEnabled")
                    : tr("thisDeviceLabel")}
            </span>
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
                    className="h-7 px-2 py-0 text-[14px] font-semibold focus-visible:!shadow-none focus-visible:border-zinc-900 dark:focus-visible:border-zinc-100"
                  />
                ) : (
                  <h2
                    className="text-[15px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate"
                    data-tip={d.name} data-tip-truncate
                  >
                    {d.name}
                    {favorite && <Star className="ml-1 inline size-3 fill-current text-amber-500" aria-label={tr("starredDevice")} />}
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
                {d.version && systemLabel && !renaming && (
                  <span aria-hidden="true" className="shrink-0 text-xs text-light-muted-text dark:text-dark-muted-text">·</span>
                )}
                {d.version && !renaming && (
                  <span
                    data-tip={isOutdated ? tr("clientOutdated", d.version, serverVersion) : undefined}
                    className={`device-version shrink-0 font-mono text-[11px] ${
                      isOutdated
                        ? "text-warning-text dark:text-warning"
                        : "text-light-muted-text dark:text-dark-muted-text"
                    }`}
                  >
                    v{d.version}
                  </span>
                )}
              </div>
            </div>
          </div>

          <div className="flex items-center gap-1.5 shrink-0">
            {isMobileController ? (
              <span
                role="status"
                className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text text-[12px] font-medium"
              >
                {tr("clientOnly")}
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
                {isMobileSharing ? tr("sharing") : d.allow_remote_control ? tr("online") : tr("hostingDisabled")}
              </span>
            ) : (
              <span
                role="status"
                className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text text-[12px] font-medium"
              >
                <span className="w-2 h-2 rounded-full bg-light-muted-text" />
                {tr("offline")}
              </span>
            )}

            <div className="relative" data-device-menu={d.id}>
              <button
                type="button"
                ref={anchor}
                aria-label={tr("deviceActions")} data-tip={tr("deviceActions")}
                aria-haspopup="menu"
                aria-expanded={menuOpen}
                onClick={onToggleMenu}
                className="p-1 rounded-md hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text"
              >
                <MoreHorizontal className="w-4 h-4" />
              </button>
              {menuOpen &&
                createPortal(
                  <div data-device-menu={d.id}>
                    <DropdownMenuContent menuRef={panel} className="fixed w-44 min-w-0 shadow-lg [&>[role=menuitem]]:justify-start [&>[role=menuitem]]:gap-2.5">
                      <small className="block px-2 pt-1 pb-0.5 opacity-60">{tr("device")}</small>
                      {onToggleFavorite && <DropdownMenuItem onClick={onToggleFavorite}>
                        <Star className={`w-3.5 h-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text ${favorite ? "fill-current" : ""}`} />
                        <span>{tr(favorite ? "unstarDevice" : "starDevice")}</span>
                      </DropdownMenuItem>}
                      <DropdownMenuItem onClick={onStartRename}>
                        <Pencil className="w-3.5 h-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                        <span>{tr("rename")}</span>
                      </DropdownMenuItem>
                      <DropdownMenuItem onClick={onStartEditMeta}>
                        <Tag className="w-3.5 h-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                        <span>{tr("groupNotes")}</span>
                      </DropdownMenuItem>
                      {canConnect && !isMobileDevice && (
                        <DropdownMenuItem
                          onClick={() => {
                            onToggleMenu();
                            onOpenTool(d, "workspace");
                          }}
                        >
                          <PanelsTopLeft className="w-3.5 h-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                          <span data-tip={tr("workspaceHint")}>{tr("displaysApps")}</span>
                        </DropdownMenuItem>
                      )}
                      <DropdownMenuSeparator />
                      <small className="block px-2 pt-1 pb-0.5 opacity-60">{tr("maintenance")}</small>
                      <DropdownMenuItem onClick={() => { onToggleMenu(); setUpdatePolicyOpen(true); }}>
                        <SlidersHorizontal className="w-3.5 h-3.5 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                        <span>{tr("updateChannel")}</span>
                      </DropdownMenuItem>
                      {canRemoteManage && (
                        <DropdownMenuItem onClick={() => onRequestCommand("update")}>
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
                  </div>,
                  document.body,
                )}
            </div>
          </div>
        </header>

        <p
          className="min-h-[18px] truncate font-mono text-[12px] tabular-nums text-light-muted-text dark:text-dark-muted-text"
          data-tip={details.join(" · ")} data-tip-truncate
        >
          {details.join(" · ")}
        </p>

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
            <div ref={connectAnchor} className="relative flex min-w-0 flex-1 items-stretch">
              <Button variant="primary" size="md" className={isMobileDevice ? "min-w-0 flex-1" : "min-w-0 flex-1 rounded-r-none"} onClick={() => { setConnectMenuOpen(false); onConnect(d); }}>
                <span className="truncate" data-tip={connectionLabel} data-tip-truncate>{connectionLabel}</span>
              </Button>
              {!isMobileDevice && (
                <Button
                  ref={connectTrigger}
                  variant="primary"
                  size="md"
                  className="device-connect-menu rounded-l-none border-l border-l-light-on-primary/20 dark:border-l-dark-on-primary/20 px-2"
                  aria-label={tr("connectionMode")}
                  data-tip={tr("connectionMode")}
                  aria-haspopup="menu"
                  aria-expanded={connectMenuOpen}
                  onClick={() => setConnectMenuOpen(previous => !previous)}
                >
                  <ChevronDown className="size-4" />
                </Button>
              )}
              {connectMenuOpen &&
                createPortal(
                  <DropdownMenuContent
                    menuRef={connectPanel}
                    className="fixed z-50 w-[min(220px,calc(100vw_-_16px))] [&>[role=menuitem]]:justify-start [&>[role=menuitem]]:gap-2.5"
                  >
                    <DropdownMenuItem onClick={() => { setConnectMenuOpen(false); onConnect(d); }}>
                      <span className="grid size-7 shrink-0 place-items-center rounded-md bg-light-surface-subtle text-light-on-surface dark:bg-dark-surface-subtle dark:text-dark-on-surface" aria-hidden="true">
                        <MonitorPlay className="size-4" />
                      </span>
                      <span className="flex flex-col">
                        <span className="font-semibold">{tr("controlMode")}</span>
                        <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text">{tr("connectControlDescription")}</span>
                      </span>
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => { setConnectMenuOpen(false); onConnect(d, true); }}>
                      <span className="grid size-7 shrink-0 place-items-center rounded-md bg-emerald-surface text-emerald-text dark:bg-online/15 dark:text-online" aria-hidden="true">
                        <Eye className="size-4" />
                      </span>
                      <span className="flex flex-col">
                        <span className="font-semibold">{tr("viewOnly")}</span>
                        <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text">{tr("connectViewOnlyDescription")}</span>
                      </span>
                    </DropdownMenuItem>
                  </DropdownMenuContent>,
                  document.body,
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
        ) : !d.online && !blockSelfConnect && d.mac_address && onlineCount > 0 ? (
          <div className="flex items-center gap-2">
            <span className="flex-1 truncate text-[12px] text-light-muted-text dark:text-dark-muted-text">
              {wakeStatus || (formatLastSeen(d.last_seen_at) ? tr("offlineLabel", formatLastSeen(d.last_seen_at)) : tr("deviceOffline"))}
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
              ? formatLastSeen(d.last_seen_at)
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
      {updatePolicyOpen && (
        <Suspense fallback={null}>
          <DeviceUpdatePolicyDialog key={policy?.device_id ?? "unavailable"} name={d.name} version={d.version}
            policy={policy} unavailableReason={tr(policyMessage)} onClose={() => setUpdatePolicyOpen(false)} />
        </Suspense>
      )}
    </article>
  );
}
