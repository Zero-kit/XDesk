import type { QuickTool } from "../../lib/toolWindow";
import { tr } from "../../i18n/index.ts";
import { useEffect, useRef, useState } from "react";
import {
  ChevronDown,
  ChevronUp,
  CircleHelp,
  EyeOff,
  Keyboard,
  Maximize2,
  Mic,
  MicOff,
  Monitor,
  PhoneOff,
  Plus,
  PanelTopOpen,
  RefreshCw,
  Volume2,
  VolumeX,
  X,
} from "lucide-react";
import { isApplePlatform, primaryShortcut, streamShortcuts, ClientMode } from "../../lib/platform";
import { desktopHostOs } from "./streamHost";
import { ControllerPreferences, SmartMouseMode } from "../../lib/prefs";
import { ConfirmDialog, SegmentedControl, WindowControls } from "../ui";
import { StreamHudExpandedPanel } from "./StreamHudExpandedPanel";
import { DisplaysMenu, PowerMenu, ShortcutsMenu } from "./StreamHudMenus";
import { displayDockMime, displayLabel, displayTip, type DisplayMode, type RemoteDisplay } from "../../lib/displayWindows";

// Keep horizontal dragging on the compositor. The dock is committed once on release.
function dockTransform(percent: number) {
  return "translate3d(calc(clamp(68px, " + percent + "vw, 100vw - 68px) - 50%), 0, 0)";
}

interface StreamHudBarProps {
  mode: ClientMode;
  deviceName: string;
  deviceOs?: string;
  canSendCAD?: boolean;
  viewOnly?: boolean;
  fixedViewOnly?: boolean;
  onToggleViewOnly?: () => void;
  connState: "connecting" | "connected" | "error";
  hudCollapsed: boolean;
  onHudCollapsedChange: (v: boolean) => void;
  displays: RemoteDisplay[];
  activeDisplayId: number | null;
  onSelectDisplay: (id: number) => void;
  onExtendDisplay?: (requested?: DisplayMode) => void;
  hiddenDisplayIds?: ReadonlySet<number>;
  onStopViewing?: (id: number) => void;
  onResumeViewing?: (id: number) => void;
  onReturnDisplay?: (requireDrop: boolean) => void;
  displayDockData?: string;
  onDisplayDrop?: (data: string) => void;
  displayBusy?: string;
  onRemoveDisplay?: (id: number) => void;
  onDisplayMode?: (id: number, width: number, height: number, hz: number) => void;
  hiddenCursor?: boolean;
  onCursorModeChange?: (mode: "local" | "remote" | "hidden") => void;
  onSendShortcut: (combo: string) => void;
  clipMode: string;
  canReceiveClip: boolean;
  onSyncClipboard: () => void;
  onTypeClipboard: () => void;
  onReceiveClipboard: () => void;
  audioOn: boolean;
  audioFailed?: boolean;
  receivingAudio: boolean;
  audioHint: string;
  onToggleAudio: () => void;
  micOn: boolean;
  micPending: boolean;
  onToggleMic: () => void;
  touchBarOpen: boolean;
  onToggleTouchBar: () => void;
  onToggleFullscreen: () => void;
  onCaptureScreenshot: () => void;
  onSendFiles: (files: FileList) => void;
  onRefreshStream: () => void;
  showMetrics: boolean;
  onToggleMetrics: () => void;
  onDisconnect: () => void;
  transportModePref: ControllerPreferences["transportMode"];
  onTransportPrefChange: (next: ControllerPreferences["transportMode"]) => void;
  smartMouse: SmartMouseMode;
  onSmartMouseChange: (next: SmartMouseMode) => void;
  remoteCursorMode: boolean;
  chroma444: boolean;
  chromaPending: boolean;
  onToggleChroma444: () => void;
  privacyBlackout: boolean;
  privacyPending: boolean;
  privacyIncomplete: boolean;
  onTogglePrivacyBlackout: () => void;
  onOpenTool: (tool: QuickTool) => void;
  onPowerAction: (action: "lock" | "sleep" | "restart" | "shutdown") => void;
  onOpenDisplayWindow?: (displayId: number) => void;
  applied: {
    quality: ControllerPreferences["quality"] | null;
    fps: number;
    bitrate: number;
  } | null;
  onQualityChange: (q: ControllerPreferences["quality"]) => void;
  onFpsCapChange: (f: ControllerPreferences["fpsCap"]) => void;
  toast: string;
  needsLockGesture: boolean;
  pointerLocked: boolean;
}

function hudShortcut(key: "H" | "I" | "O") {
  return primaryShortcut(key, true);
}

export function StreamHudBar({
  mode,
  deviceName,
  deviceOs,
  canSendCAD,
  viewOnly = false,
  fixedViewOnly = false,
  onToggleViewOnly,
  connState,
  hudCollapsed,
  onHudCollapsedChange,
  displays,
  activeDisplayId,
  onSelectDisplay,
  onExtendDisplay,
  hiddenDisplayIds,
  onStopViewing,
  onResumeViewing,
  onReturnDisplay,
  displayDockData,
  onDisplayDrop,
  onDisplayMode,
  displayBusy,
  onRemoveDisplay,
  hiddenCursor,
  onCursorModeChange,
  onSendShortcut,
  clipMode,
  canReceiveClip,
  onSyncClipboard,
  onTypeClipboard,
  onReceiveClipboard,
  audioOn,
  audioFailed,
  receivingAudio,
  audioHint,
  onToggleAudio,
  micOn,
  micPending,
  onToggleMic,
  touchBarOpen,
  onToggleTouchBar,
  onToggleFullscreen,
  onCaptureScreenshot,
  onSendFiles,
  onRefreshStream,
  showMetrics,
  onToggleMetrics,
  onDisconnect,
  transportModePref,
  onTransportPrefChange,
  smartMouse,
  onSmartMouseChange,
  remoteCursorMode,
  chroma444,
  chromaPending,
  onToggleChroma444,
  privacyBlackout,
  privacyPending,
  privacyIncomplete,
  onTogglePrivacyBlackout,
  onOpenTool,
  onPowerAction,
  onOpenDisplayWindow,
  applied,
  onQualityChange,
  onFpsCapChange,
  toast,
  needsLockGesture,
  pointerLocked,
}: StreamHudBarProps) {
  const [hudExpanded, setHudExpanded] = useState(false);
  const connected = connState === "connected";
  const canControl = connected && !viewOnly;
  const hostOs = desktopHostOs(deviceOs);
  const canManageDisplays = canControl && hostOs === "Windows";
  const settingsHint = viewOnly
    ? tr(hudExpanded ? "collapseWatchSettings" : "expandWatchSettings")
    : tr(hudExpanded ? "collapseToolsAndQualitySettings" : "expandToolsAndQualitySettings");
  const [creatingDisplay, setCreatingDisplay] = useState(false);
  const [contextDisplay, setContextDisplay] = useState<number | null>(null);
  const contextAnchor = useRef<HTMLButtonElement | null>(null);
  const [removeDisplay, setRemoveDisplay] = useState<RemoteDisplay | null>(null);
  const [openMenu, setOpenMenu] = useState<"shortcuts" | "displays" | "power" | null>(null);
  const [help, setHelp] = useState(false);
  const [dock, setDock] = useState(() => Number(localStorage.getItem("xdesk.hud.x")) || 50);
  const handle = useRef<HTMLDivElement>(null);
  const drag = useRef({ start: 0, moved: false, offset: 0 });
  const [idle, setIdle] = useState(false);
  useEffect(() => {
    setOpenMenu(null);
    if (!canControl) setRemoveDisplay(null);
    setHelp(false);
    setIdle(false);
    if (!hudCollapsed) return;
    const timer = setTimeout(() => setIdle(true), 4500);
    return () => clearTimeout(timer);
  }, [hudCollapsed, hudExpanded, viewOnly, connected, hostOs]);
  const shortcutsOpen = openMenu === "shortcuts";
  const shortcutsBtnRef = useRef<HTMLButtonElement | null>(null);
  const displaysOpen = openMenu === "displays";
  const hasDisplayMenu = displays.length > 1 || displays.some(d => d.managed);
  const displaysBtnRef = useRef<HTMLButtonElement | null>(null);
  const addDisplayBtnRef = useRef<HTMLButtonElement | null>(null);
  const displayAnchor = contextDisplay != null ? contextAnchor : creatingDisplay ? addDisplayBtnRef : displaysBtnRef;
  const powerOpen = openMenu === "power";
  const powerBtnRef = useRef<HTMLButtonElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (displaysOpen && (contextDisplay != null ? !displays.some(d => d.id === contextDisplay) :
      creatingDisplay ? displays.length === 0 : !hasDisplayMenu)) setOpenMenu(null);
  }, [displaysOpen, displays, contextDisplay, creatingDisplay, hasDisplayMenu]);
  const dragTab = useRef<{ id: number; x: number; y: number } | null>(null);
  const suppressDisplayClick = useRef(false);
  const [tearOffReady, setTearOffReady] = useState(false);
  const tearOffThreshold = 48;
  const outsideToolbar = (target: HTMLElement, x: number, y: number) => {
    const bounds = target.closest("[data-stream-toolbar]")?.getBoundingClientRect();
    return !!bounds && (x < bounds.left || x > bounds.right || y < bounds.top || y > bounds.bottom);
  };
  const activeDisplay = displays.find((d) => d.id === activeDisplayId);
  const [pendingDisplay, setPendingDisplay] = useState<number | null>(null);
  const selectedDisplay = pendingDisplay ?? activeDisplayId;
  const visibleDisplays = displays.filter(d => !hiddenDisplayIds?.has(d.id) || d.id === selectedDisplay);
  const selectDisplay = (id: number) => {
    if (suppressDisplayClick.current) { suppressDisplayClick.current = false; return; }
    if (hiddenDisplayIds?.has(id)) { onResumeViewing?.(id); return; }
    if (id === selectedDisplay) return;
    setPendingDisplay(id);
    onSelectDisplay(id);
  };
  useEffect(() => {
    if (pendingDisplay === null) return;
    const timer = window.setTimeout(() => setPendingDisplay(null), 1500);
    return () => window.clearTimeout(timer);
  }, [pendingDisplay]);
  useEffect(() => {
    if (activeDisplayId === pendingDisplay || !displays.some(d => d.id === pendingDisplay)) {
      setPendingDisplay(null);
    }
  }, [activeDisplayId, displays, pendingDisplay]);
  const switchingKey = useRef(false);
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.code !== "KeyD") return;
      if (event.type === "keydown" && !event.repeat) {
        const el = event.target;
        const editable = el instanceof HTMLElement && (el.isContentEditable || el.closest("input, textarea, select, [data-stream-local-input]"));
        switchingKey.current = !editable && !fixedViewOnly && connState === "connected" && visibleDisplays.length > 1 &&
          event.ctrlKey && event.altKey && !event.getModifierState("AltGraph");
        if (switchingKey.current) {
          const i = visibleDisplays.findIndex(d => d.id === selectedDisplay);
          selectDisplay(visibleDisplays[(i + 1) % visibleDisplays.length].id);
        }
      }
      if (!switchingKey.current) return;
      event.preventDefault();
      event.stopImmediatePropagation();
      if (event.type === "keyup") switchingKey.current = false;
    };
    window.addEventListener("keydown", onKey, true);
    window.addEventListener("keyup", onKey, true);
    return () => {
      window.removeEventListener("keydown", onKey, true);
      window.removeEventListener("keyup", onKey, true);
    };
  }, [displays, hiddenDisplayIds, selectedDisplay, connState, fixedViewOnly, onSelectDisplay]);
  const canExtend = canManageDisplays && onExtendDisplay && displays.length > 0 && displays.filter(d => d.managed).length < 4;
  const macExtension = canControl && onExtendDisplay && hostOs === "macOS" && displays.some(d => d.is_main && !d.is_virtual);
  const hiddenCount = displays.length - visibleDisplays.length;
  const displayMenuHint = hiddenCount ? `${tr("displayMenuHint")} · ${tr("displayHiddenCount", hiddenCount)}` : tr("displayMenuHint");
  const canRemoveDisplay = (d: RemoteDisplay) => Boolean(canManageDisplays && d.managed && d.is_virtual && d.removable && displays.length > 1 && !displayBusy && onRemoveDisplay);
  const requestRemoveDisplay = (id: number) => {
    const display = displays.find(d => d.id === id);
    if (display && canRemoveDisplay(display)) {
      if (document.pointerLockElement) document.exitPointerLock();
      setRemoveDisplay(display);
    }
  };

  return (
    <header
      onTouchStart={(e) => e.stopPropagation()}
      onTouchMove={(e) => e.stopPropagation()}
      onTouchEnd={(e) => e.stopPropagation()}
      onMouseMove={(e) => e.stopPropagation()}
      onClick={(e) => e.stopPropagation()}
      className={`dark stream-controls relative z-20 flex flex-col items-center gap-2 pointer-events-none cursor-default ${hudCollapsed ? "shrink-0" : "min-h-0 px-4 pt-3"}`}
    >
      {hudCollapsed ? (
        <div
          ref={handle}
          style={{ transform: dockTransform(dock) }}
          className="self-start pointer-events-auto group touch-none"
        >
          <button
            type="button"
            aria-label={tr("showControls")}
            data-tip={tr("showControlsHint")} data-tip-kbd={hudShortcut("H")}
            onPointerDown={(e) => {
              if (!e.isPrimary || e.button !== 0) return;
              const box = e.currentTarget.getBoundingClientRect();
              drag.current = { start: e.clientX, moved: false, offset: box.left + box.width / 2 - e.clientX };
              e.currentTarget.setPointerCapture(e.pointerId);
            }}
            onPointerMove={(e) => {
              if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
              if (Math.abs(e.clientX - drag.current.start) > 4) drag.current.moved = true;
              if (drag.current.moved && handle.current) {
                handle.current.style.transform = dockTransform(((e.clientX + drag.current.offset) * 100) / innerWidth);
              }
            }}
            onPointerCancel={() => {
              if (handle.current) handle.current.style.transform = dockTransform(dock);
            }}
            onPointerUp={(e) => {
              if (!drag.current.moved || !e.currentTarget.hasPointerCapture(e.pointerId)) return;
              const next = Math.max(1, Math.min(99, ((e.clientX + drag.current.offset) * 100) / innerWidth));
              if (handle.current) handle.current.style.transform = dockTransform(next);
              setDock(next);
              localStorage.setItem("xdesk.hud.x", String(next));
            }}
            onClick={(e) => {
              e.stopPropagation();
              if (!e.detail || !drag.current.moved) onHudCollapsedChange(false);
            }}
            onMouseDown={(e) => e.stopPropagation()}
            onMouseUp={(e) => e.stopPropagation()}
            className={`${idle ? "-translate-y-3/4" : "translate-y-0"} h-5 px-4 rounded-full bg-hud-surface/80 group-hover:bg-hud-surface/95 backdrop-blur-md border border-hud-border/80 text-hud-muted group-hover:text-hud-text flex items-center gap-1 hud-handle opacity-90 group-hover:translate-y-0 focus-visible:translate-y-0 shadow-sm`}
          >
            <ChevronDown className="w-3.5 h-3.5" />
            <span className="text-[11px] font-medium">XDesk</span>
            <small className="text-[10px]">{tr("toolbar")}</small>
          </button>
        </div>
      ) : (
        <div data-stream-toolbar
          onMouseMove={(e) => e.stopPropagation()}
          onWheel={(e) => e.stopPropagation()}
          className={`${hudExpanded ? "hud-panel w-[1120px]" : ""} pointer-events-auto cursor-default bg-hud-surface/90 backdrop-blur-md max-w-full max-h-[75dvh] overflow-auto overscroll-contain [&>*]:shrink-0 border border-hud-border text-hud-text rounded-lg px-4 py-2 shadow-md flex flex-col gap-2 animate-panel-enter`}
          onClick={(e) => e.stopPropagation()}
          onMouseDown={(e) => e.stopPropagation()}
          onMouseUp={(e) => e.stopPropagation()}
        >
          <div className="flex flex-wrap items-center gap-2">
            <div className="flex items-center gap-1.5 pr-2 border-r border-light-border dark:border-dark-border">
              <span
                className={`w-2 h-2 rounded-full shrink-0 ${connState === "connected" ? "bg-online" : connState === "error" ? "bg-error" : "bg-warning"}`}
              />
              <span
                className="max-w-[160px] truncate text-[13px] text-light-on-surface dark:text-dark-on-surface font-semibold"
                data-tip={deviceName} data-tip-truncate
              >
                {deviceName}
              </span>
            </div>

            {onToggleViewOnly && (
              <button type="button" aria-pressed={viewOnly} onClick={onToggleViewOnly}
                className="rounded-sm border border-light-border px-2 py-1 text-xs hover:bg-light-surface-subtle dark:border-dark-border dark:hover:bg-dark-surface-subtle aria-pressed:border-online/40 aria-pressed:bg-online/15 aria-pressed:text-online">
                {viewOnly ? `${tr("viewOnly")} · ${tr("resumeControl")}` : tr("viewOnly")}
              </button>
            )}
            {fixedViewOnly ? (
              <span className="px-2 py-0.5 rounded-full border border-hud-border bg-hud-surface text-hud-text text-[11px]">{tr("viewOnly")}</span>
            ) : (
              <>
                {onReturnDisplay && (
                  <button type="button" className="mr-1 inline-flex items-center gap-1 rounded-sm px-2 py-1 text-xs hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle" onClick={() => onReturnDisplay(false)}>
                    <PanelTopOpen className="size-3.5" />{tr("returnDisplayTab")}
                  </button>
                )}
                {connected && (hasDisplayMenu || (canExtend && displays.length === 1)) && (
                  <div className="flex items-center gap-1 min-w-0 pr-2 border-r border-light-border dark:border-dark-border">
                    <div className="flex min-w-0 max-w-[min(420px,66vw)]"
                      onDragOver={e => {
                        if (onDisplayDrop && e.dataTransfer.types.includes(displayDockMime)) {
                          e.preventDefault();
                          e.dataTransfer.dropEffect = "move";
                        }
                      }}
                      onDrop={e => {
                        const data = e.dataTransfer.getData(displayDockMime);
                        if (data) { e.preventDefault(); onDisplayDrop?.(data); }
                      }}>
                      <SegmentedControl
                        displayTabs
                        ariaLabel={tr("displayLabel")}
                        value={selectedDisplay}
                        onChange={selectDisplay}
                        options={visibleDisplays.map((display, index) => ({
                          value: display.id,
                          tip: displayTip(display),
                          onContextMenu: (event) => {
                            event.preventDefault();
                            if (displays.length < 2 && !display.managed) return;
                            if (contextDisplay !== display.id) contextAnchor.current = event.currentTarget;
                            setContextDisplay(display.id);
                            setCreatingDisplay(false);
                            setOpenMenu("displays");
                          },
                          action: canRemoveDisplay(display) ? (
                            <button type="button" aria-label={tr("displayRemoveTitle", displayLabel(display))} data-tip={tr("displayRemoveConfirm")}
                              className={`mr-0.5 rounded-sm p-1 text-light-muted-text hover:bg-error-surface hover:text-error-text dark:text-dark-muted-text dark:hover:bg-hud-danger-bg dark:hover:text-hud-danger ${display.id === selectedDisplay ? "" : "invisible group-hover/tab:visible group-focus-within/tab:visible"}`}
                              onClick={() => requestRemoveDisplay(display.id)}><X className="size-3" /></button>
                          ) : undefined,
                          label: (
                            <span className={`flex items-center gap-1.5 ${tearOffReady ? "cursor-grabbing" : ""}`}
                              draggable={Boolean(onReturnDisplay && display.id === selectedDisplay)}
                              onDragStart={e => {
                                if (displayDockData) e.dataTransfer.setData(displayDockMime, displayDockData);
                                e.dataTransfer.effectAllowed = "move";
                              }}
                              onDragEnd={e => {
                                if (e.dataTransfer.dropEffect === "none") onReturnDisplay?.(true);
                              }}
                              onPointerDown={e => {
                                if (!onOpenDisplayWindow || onReturnDisplay || e.button !== 0 || e.pointerType !== "mouse") return;
                                dragTab.current = {id:display.id,x:e.clientX,y:e.clientY};
                                e.currentTarget.setPointerCapture(e.pointerId);
                              }}
                              onPointerMove={e => {
                                const drag = dragTab.current;
                                if (!drag) return;
                                setTearOffReady(Math.hypot(drag.x-e.clientX,drag.y-e.clientY) >= tearOffThreshold &&
                                  outsideToolbar(e.currentTarget,e.clientX,e.clientY));
                              }}
                              onLostPointerCapture={() => { dragTab.current = null; setTearOffReady(false); }}
                              onPointerCancel={() => { dragTab.current = null; setTearOffReady(false); }}
                              onPointerUp={e => {
                                const drag = dragTab.current;
                                dragTab.current = null;
                                setTearOffReady(false);
                                if (!drag || Math.hypot(drag.x-e.clientX,drag.y-e.clientY) < tearOffThreshold ||
                                  !outsideToolbar(e.currentTarget,e.clientX,e.clientY)) return;
                                suppressDisplayClick.current = true;
                                window.setTimeout(() => { suppressDisplayClick.current = false; },0);
                                onOpenDisplayWindow?.(drag.id);
                              }}>
                              <Monitor className="w-3.5 h-3.5" />
                              {display.is_main && <span className="text-warning-text dark:text-warning" aria-label={tr("primary")}>★</span>}
                              {display.is_virtual && (
                                <span aria-label={tr("virtual")}
                                  className="inline-flex h-4 min-w-4 items-center justify-center rounded-full border border-light-border bg-light-surface-subtle dark:border-dark-border dark:bg-dark-surface-subtle px-1 font-mono text-[10px] leading-none">
                                  V
                                </span>
                              )}
                              <span className="max-w-[104px] truncate">{displayLabel(display) || index + 1}</span>
                            </span>
                          ),
                        }))}
                      />
                    </div>
                    {(canExtend || (displayBusy && canManageDisplays)) && (
                      <button ref={addDisplayBtnRef} type="button" aria-label={displayBusy || tr("addWirelessDisplay")} data-tip={displayBusy || tr("addWirelessDisplay")}
                        disabled={Boolean(displayBusy)} aria-busy={Boolean(displayBusy)}
                        onClick={() => { setContextDisplay(null); setCreatingDisplay(true); setOpenMenu(displaysOpen && creatingDisplay ? null : "displays"); }}
                        className="rounded-sm p-1 text-light-muted-text dark:text-dark-muted-text hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle">
                        {displayBusy ? <RefreshCw className="size-3.5 motion-safe:animate-spin" /> : <Plus className="size-3.5" />}
                      </button>
                    )}
                    {hasDisplayMenu && <button ref={displaysBtnRef} type="button" aria-expanded={displaysOpen}
                      aria-haspopup="menu" aria-label={displayMenuHint} data-tip={displayMenuHint}
                      onClick={() => { setContextDisplay(null); setCreatingDisplay(false); setOpenMenu(displaysOpen && !creatingDisplay && contextDisplay == null ? null : "displays"); }}
                      className="relative rounded-sm p-1 text-light-muted-text dark:text-dark-muted-text hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle">
                      <ChevronDown className="w-3.5 h-3.5" />
                      {hiddenCount > 0 && <span className="absolute right-0 top-0 size-1.5 rounded-full bg-online" aria-hidden="true" />}
                    </button>}
                  </div>
                )}

                {macExtension && (
                  <button type="button" disabled={Boolean(displayBusy)} aria-busy={Boolean(displayBusy)}
                    data-tip={displayBusy || tr("wirelessDisplayHelp")}
                    onClick={() => onExtendDisplay?.()}
                    className="inline-flex items-center gap-1 rounded-sm px-2 py-1 text-xs disabled:opacity-50 enabled:hover:bg-dark-surface-subtle">
                    {displayBusy ? <RefreshCw className="size-3.5 motion-safe:animate-spin" /> : <Monitor className="size-3.5" />}
                    {tr("wirelessDisplay")}
                  </button>
                )}
                {!viewOnly && hostOs && (
                <button
                  ref={shortcutsBtnRef}
                  type="button"
                  disabled={!connected}
                  aria-expanded={shortcutsOpen}
                  aria-haspopup="menu"
                  data-tip={tr("sendRemoteShortcutsHint")}
                  onClick={() => {
                    setOpenMenu(shortcutsOpen ? null : "shortcuts");
                  }}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm disabled:opacity-50 disabled:cursor-not-allowed enabled:hover:bg-light-surface-subtle dark:enabled:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium ${
                    shortcutsOpen ? "bg-light-surface-subtle dark:bg-dark-surface-subtle" : ""
                  }`}
                >
                  <Keyboard className="w-3.5 h-3.5" />
                  <span>{tr("sendRemoteShortcuts")}</span>
                  <ChevronDown
                    className={`w-3 h-3 opacity-70 transition-transform ${shortcutsOpen ? "rotate-180" : ""}`}
                  />
                </button>
                )}
              </>
            )}

            {canControl && canReceiveClip && clipMode !== "off" && (
              <button
                type="button"
                onClick={onReceiveClipboard}
                className="rounded-sm px-2 py-1 text-[12px] bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
              >
                {tr("pasteRemoteText")}
              </button>
            )}

            <button
              type="button"
              data-tip={
                audioOn
                  ? audioFailed
                    ? tr("remoteAudioUnavailable")
                    : receivingAudio
                      ? tr("muteRemoteAudio")
                      : tr("enabledWaitingForRemoteAudio")
                  : audioHint || tr("enableRemoteAudio")
              }
              aria-pressed={audioOn}
              onClick={onToggleAudio}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                audioOn && !audioFailed
                  ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                  : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
              }`}
            >
              {audioOn ? <Volume2 className="w-3.5 h-3.5" /> : <VolumeX className="w-3.5 h-3.5" />}
              <span>{tr("audio")}</span>
            </button>

            {!viewOnly && (
              <button
                type="button"
                disabled={connState !== "connected"}
                aria-pressed={micOn}
                data-tip={
                  micPending ? tr("micCancel") : micOn ? tr("disableMicrophoneForwarding") : tr("microphoneHelp")
                }
                onClick={onToggleMic}
                className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                  connState !== "connected"
                    ? "border-transparent text-light-muted-text dark:text-dark-muted-text opacity-50 cursor-not-allowed"
                    : micOn
                      ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                      : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                }`}
              >
                {micOn ? <Mic className="w-3.5 h-3.5" /> : <MicOff className="w-3.5 h-3.5" />}
                <span>{tr(micPending ? "micConnecting" : "microphone")}</span>
              </button>
            )}

            <button
              type="button"
              onClick={onToggleFullscreen}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium"
            >
              <Maximize2 className="w-3.5 h-3.5" />
              <span>{tr("fullScreen")}</span>
            </button>

            <button
              type="button"
              data-tip={tr("hideToolbarHint")} data-tip-kbd={hudShortcut("H")}
              onClick={() => onHudCollapsedChange(true)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface text-[12px] font-medium"
            >
              <EyeOff className="w-3.5 h-3.5" />
              <span>{tr("hide")}</span>
            </button>

            {canControl && needsLockGesture && !pointerLocked && (
              <span
                data-tip={tr("pointerLockHint")}
                className="px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[11px] text-light-muted-text dark:text-dark-muted-text"
              >
                {tr("clickToLock")}
              </span>
            )}

            <div className="ml-auto flex items-center gap-2">
              <button
                type="button"
                className="inline-flex items-center justify-center w-7 h-7 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                aria-label={tr("shortcutReference")}
                aria-expanded={help}
                data-tip={tr("shortcutReference")}
                onClick={() => setHelp(!help)}
              >
                <CircleHelp aria-hidden className="size-4" />
              </button>
              <button
                type="button"
                data-tip={settingsHint}
                aria-label={settingsHint}
                aria-expanded={hudExpanded}
                onClick={() => setHudExpanded((v) => !v)}
                className={`inline-flex items-center justify-center gap-1 h-7 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text ${viewOnly ? "px-1.5 text-xs" : "w-7"}`}
              >
                {viewOnly && <span className="hidden sm:inline">{tr("watchSettings")}</span>}
                {hudExpanded ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
              </button>

              <span className="mx-2 h-5 border-l border-dark-border" />
              <button
                type="button"
                onClick={onDisconnect}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-error-surface dark:bg-hud-danger-bg border border-error-border dark:border-hud-danger/30 text-error-text dark:text-hud-danger text-[12px] font-medium hover:opacity-90"
              >
                <PhoneOff className="w-3.5 h-3.5" />
                <span>{tr("disconnect")}</span>
              </button>
            </div>
            {mode === "desktop" && <WindowControls />}
          </div>

          {help && (
            <div className="rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle px-3 py-1.5 text-[11px] text-light-muted-text dark:text-dark-muted-text">
              {tr("streamShortcuts", hudShortcut("H"), hudShortcut("I"), hudShortcut("O"))}
              {connected && !fixedViewOnly && visibleDisplays.length > 1 && <> · {isApplePlatform() ? "⌃⌥D" : "Ctrl+Alt+D"} {tr("nextDisplay")}</>}
              {onToggleViewOnly && <> · {streamShortcuts().viewOnly} {tr("viewOnly")}</>}
              {!viewOnly && navigator.maxTouchPoints > 0 && <> · {tr("touchKeysShortcut")}</>}
            </div>
          )}
          {hudExpanded && (
            <StreamHudExpandedPanel
              fixedProfile={fixedViewOnly}
              viewOnly={viewOnly}
              connState={connState}
              clipMode={clipMode}
              showMetrics={showMetrics}
              touchBarOpen={touchBarOpen}
              chroma444={chroma444}
              chromaPending={chromaPending}
              privacyBlackout={privacyBlackout}
              privacyPending={privacyPending}
              privacyIncomplete={privacyIncomplete}
              powerOpen={powerOpen}
              powerBtnRef={powerBtnRef}
              fileInputRef={fileInputRef}
              transportModePref={transportModePref}
              smartMouse={smartMouse}
              remoteCursorMode={remoteCursorMode}
              hiddenCursor={Boolean(hiddenCursor)}
              activeDisplay={activeDisplay}
              applied={applied}
              onCloseExpanded={() => setHudExpanded(false)}
              onSyncClipboard={onSyncClipboard}
              onTypeClipboard={onTypeClipboard}
              onCaptureScreenshot={onCaptureScreenshot}
              onSendFiles={onSendFiles}
              onOpenTool={onOpenTool}
              onRefreshStream={onRefreshStream}
              onToggleMetrics={onToggleMetrics}
              onToggleTouchBar={onToggleTouchBar}
              onToggleChroma444={onToggleChroma444}
              onTogglePrivacyBlackout={onTogglePrivacyBlackout}
              onTogglePowerMenu={() => setOpenMenu(powerOpen ? null : "power")}
              onTransportPrefChange={onTransportPrefChange}
              onSmartMouseChange={onSmartMouseChange}
              onCursorModeChange={onCursorModeChange}
              onQualityChange={onQualityChange}
              onFpsCapChange={onFpsCapChange}
            />
          )}
        </div>
      )}

      {canControl && hostOs && shortcutsOpen && !hudCollapsed && (
        <ShortcutsMenu
          anchor={shortcutsBtnRef}
          deviceOs={deviceOs}
          canSendCAD={canSendCAD}
          onSendShortcut={onSendShortcut}
          onClose={() => setOpenMenu(null)}
        />
      )}

      {connected && displaysOpen && !hudCollapsed && (contextDisplay != null || creatingDisplay || hasDisplayMenu) && (
        <DisplaysMenu
          anchor={displayAnchor}
          displays={displays}
          activeDisplayId={selectedDisplay}
          contextDisplayId={contextDisplay}
          busy={displayBusy}
          onSelectDisplay={selectDisplay}
          onOpenDisplayWindow={onOpenDisplayWindow}
          onDisplayMode={canManageDisplays ? onDisplayMode : undefined}
          onCreateDisplay={creatingDisplay && canExtend ? onExtendDisplay : undefined}
          canStopViewing={visibleDisplays.length > 1}
          hiddenDisplayIds={hiddenDisplayIds}
          onStopViewing={onStopViewing}
          onRemoveDisplay={canManageDisplays && onRemoveDisplay ? requestRemoveDisplay : undefined}
          onClose={() => setOpenMenu(null)}
        />
      )}

      {removeDisplay && canRemoveDisplay(removeDisplay) && <ConfirmDialog open danger confirmOnEnter
        title={tr("displayRemoveTitle", displayLabel(removeDisplay))}
        description={tr("displayRemoveDescription")}
        confirmLabel={tr("displayRemoveConfirm")}
        onCancel={() => setRemoveDisplay(null)}
        onConfirm={() => {
          const current = displays.find(d => d.id === removeDisplay.id);
          if (current && canRemoveDisplay(current)) onRemoveDisplay?.(current.id);
          setRemoveDisplay(null);
        }} />}
      {displayBusy && <div role="status" className="sr-only">{displayBusy}</div>}

      {canControl && powerOpen && !hudCollapsed && (
        <PowerMenu anchor={powerBtnRef} onPowerAction={onPowerAction} onClose={() => setOpenMenu(null)} />
      )}

      {tearOffReady && <div role="status" className="pointer-events-none rounded-full border border-hud-border bg-hud-surface/90 px-2 py-1 text-xs text-hud-text">{tr("releaseToOpenDisplay")}</div>}
      {toast && (
        <div role="status" data-stream-toast className="bg-light-surface/90 dark:bg-dark-surface/90 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface text-[12px] px-3 py-1 rounded-full pointer-events-none animate-toast-enter">
          {toast}
        </div>
      )}
    </header>
  );
}
