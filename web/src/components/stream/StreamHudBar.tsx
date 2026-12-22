import type { QuickTool } from "../../lib/toolWindow";
import { tr } from "../../i18n/index.ts";
import { useMenuPlacement } from "../../hooks/useMenuPlacement";
import { useEffect, useRef, useState } from "react";
import {
  Activity,
  Camera,
  ChevronDown,
  ChevronUp,
  ClipboardCheck,
  ClipboardType,
  EyeOff,
  FolderOpen,
  Terminal,
  Keyboard,
  Maximize2,
  Mic,
  MicOff,
  Monitor,
  Smartphone,
  PhoneOff,
  Plus,
  PanelTopOpen,
  Power,
  RefreshCw,
  ShieldOff,
  Upload,
  Volume2,
  VolumeX,
  X,
} from "lucide-react";
import { isApplePlatform, primaryShortcut, ClientMode } from "../../lib/platform";
import { ControllerPreferences, QUALITY_OPTIONS, SmartMouseMode } from "../../lib/prefs";
import { MAX_TRANSFER_FILE_MB } from "../../lib/product";
import { ConfirmDialog, SegmentedControl, WindowControls } from "../ui";
import { DisplaysMenu, PowerMenu, ShortcutsMenu } from "./StreamHudMenus";
import { displayDockMime, displayLabel, displayTip, type DisplayMode, type RemoteDisplay } from "../../lib/displayWindows";

interface StreamHudBarProps {
  mode: ClientMode;
  deviceName: string;
  deviceOs?: string;
  viewOnly?: boolean;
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
  audioKbps?: number | null;
  audioHint: string;
  onToggleAudio: () => void;
  micOn: boolean;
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
  onToggleChroma444: () => void;
  privacyBlackout: boolean;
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
  viewOnly = false,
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
  audioKbps,
  audioHint,
  onToggleAudio,
  micOn,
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
  onToggleChroma444,
  privacyBlackout,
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
  const [creatingDisplay, setCreatingDisplay] = useState(false);
  const [contextDisplay, setContextDisplay] = useState<number | null>(null);
  const contextAnchor = useRef<HTMLButtonElement | null>(null);
  const [removeDisplay, setRemoveDisplay] = useState<RemoteDisplay | null>(null);
  const [openMenu, setOpenMenu] = useState<"shortcuts" | "displays" | "power" | null>(null);
  const [help, setHelp] = useState(false);
  const [dock, setDock] = useState(() => Number(localStorage.getItem("xdesk.hud.x")) || 50);
  const drag = useRef({ start: 0, moved: false });
  const [idle, setIdle] = useState(false);
  useEffect(() => {
    setOpenMenu(null);
    setHelp(false);
    setIdle(false);
    const timer = setTimeout(() => setIdle(true), 4500);
    return () => clearTimeout(timer);
  }, [hudCollapsed, hudExpanded]);
  const shortcutsOpen = openMenu === "shortcuts";
  const shortcutsBtnRef = useRef<HTMLButtonElement | null>(null);
  const shortcutsMenuRef = useRef<HTMLDivElement | null>(null);
  const displaysOpen = openMenu === "displays";
  const hasDisplayMenu = displays.length > 1 || displays.some(d => d.managed);
  const displaysBtnRef = useRef<HTMLButtonElement | null>(null);
  const addDisplayBtnRef = useRef<HTMLButtonElement | null>(null);
  const displayAnchor = contextDisplay != null ? contextAnchor : creatingDisplay ? addDisplayBtnRef : displaysBtnRef;
  const displaysMenuRef = useRef<HTMLDivElement | null>(null);
  const powerOpen = openMenu === "power";
  const powerBtnRef = useRef<HTMLButtonElement | null>(null);
  const powerMenuRef = useRef<HTMLDivElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  useMenuPlacement(shortcutsOpen, shortcutsBtnRef, shortcutsMenuRef);
  useEffect(() => {
    if (displaysOpen && (contextDisplay != null ? !displays.some(d => d.id === contextDisplay) :
      creatingDisplay ? displays.length === 0 : !hasDisplayMenu)) setOpenMenu(null);
  }, [displaysOpen, displays, contextDisplay, creatingDisplay, hasDisplayMenu]);
  useMenuPlacement(displaysOpen, displayAnchor, displaysMenuRef);
  useMenuPlacement(powerOpen, powerBtnRef, powerMenuRef);
  useEffect(() => {
    if (!openMenu) return;
    const [anchor, panel] =
      openMenu === "power"
        ? [powerBtnRef, powerMenuRef]
        : openMenu === "displays"
          ? [displayAnchor, displaysMenuRef]
          : [shortcutsBtnRef, shortcutsMenuRef];
    const outside = (e: PointerEvent) => {
      if (!anchor.current?.contains(e.target as Node) && !panel.current?.contains(e.target as Node)) setOpenMenu(null);
    };
    const escape = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpenMenu(null);
    };
    window.addEventListener("pointerdown", outside);
    window.addEventListener("keydown", escape);
    return () => {
      window.removeEventListener("pointerdown", outside);
      window.removeEventListener("keydown", escape);
    };
  }, [openMenu, displayAnchor]);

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
        const editable = el instanceof HTMLElement && (el.isContentEditable || el.matches("input, textarea, select"));
        switchingKey.current = !editable && !viewOnly && connState === "connected" && visibleDisplays.length > 1 &&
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
  }, [displays, hiddenDisplayIds, selectedDisplay, connState, viewOnly, onSelectDisplay]);
  const canExtend = onExtendDisplay && /^(win32|windows)/i.test(deviceOs ?? "") && displays.length > 0 && displays.filter(d => d.managed).length < 4;
  const hiddenCount = displays.length - visibleDisplays.length;
  const displayMenuHint = hiddenCount ? `${tr("displayMenuHint")} · ${tr("displayHiddenCount", hiddenCount)}` : tr("displayMenuHint");
  const canRemoveDisplay = (d: RemoteDisplay) => Boolean(d.managed && d.is_virtual && d.removable && displays.length > 1 && !displayBusy && onRemoveDisplay);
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
      className={`stream-controls relative z-20 px-4 flex flex-col items-center gap-2 pointer-events-none ${hudCollapsed ? "pt-1.5" : "pt-3"}`}
    >
      {hudCollapsed ? (
        <div
          style={{ left: `clamp(68px, ${dock}%, 100% - 68px)` }}
          className="absolute top-0 -translate-x-1/2 pointer-events-auto group touch-none"
        >
          <button
            type="button"
            aria-label={tr("showControls")}
            data-tip={tr("showControlsHint")} data-tip-kbd={hudShortcut("H")}
            onPointerDown={(e) => {
              drag.current = { start: e.clientX, moved: false };
              e.currentTarget.setPointerCapture(e.pointerId);
            }}
            onPointerMove={(e) => {
              if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
              if (Math.abs(e.clientX - drag.current.start) > 4) drag.current.moved = true;
              if (drag.current.moved) setDock(Math.max(1, Math.min(99, (e.clientX * 100) / innerWidth)));
            }}
            onPointerUp={(e) => {
              if (drag.current.moved)
                localStorage.setItem("xdesk.hud.x", String(Math.max(1, Math.min(99, (e.clientX * 100) / innerWidth))));
            }}
            onClick={(e) => {
              e.stopPropagation();
              if (!e.detail || !drag.current.moved) onHudCollapsedChange(false);
            }}
            onMouseDown={(e) => e.stopPropagation()}
            onMouseUp={(e) => e.stopPropagation()}
            className={`${idle ? "-translate-y-3/4" : "translate-y-0"} h-5 px-4 rounded-full bg-light-surface/75 dark:bg-dark-surface/75 group-hover:bg-light-surface/95 dark:group-hover:bg-dark-surface/95 backdrop-blur-md border border-light-border/70 dark:border-dark-border/70 text-light-muted-text dark:text-dark-muted-text group-hover:text-light-on-surface dark:group-hover:text-dark-on-surface flex items-center gap-1 transition-all duration-150 opacity-90 group-hover:translate-y-0 focus-visible:translate-y-0 shadow-sm`}
          >
            <ChevronDown className="w-3.5 h-3.5" />
            <span className="text-[11px] font-medium">XDesk</span>
            {!idle && <small className="text-[10px]">{tr("toolbar")}</small>}
          </button>
        </div>
      ) : (
        <div data-stream-toolbar
          onMouseMove={(e) => e.stopPropagation()}
          onWheel={(e) => e.stopPropagation()}
          className={`${hudExpanded ? "hud-panel w-[1120px]" : ""} pointer-events-auto cursor-default bg-light-surface dark:bg-dark-surface max-w-full max-h-[75vh] overflow-auto border border-light-border dark:border-dark-border rounded-lg px-4 py-2 shadow-md flex flex-col gap-2 animate-panel-enter`}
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

            {viewOnly ? (
              <span className="px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[11px] font-medium text-light-muted-text dark:text-dark-muted-text">
                {tr("viewOnly")}
              </span>
            ) : (
              <>
                {onReturnDisplay && (
                  <button type="button" className="mr-1 inline-flex items-center gap-1 rounded-sm border-r border-light-border px-2 py-1 text-xs hover:bg-light-surface-subtle dark:border-dark-border dark:hover:bg-dark-surface-subtle" onClick={() => onReturnDisplay(false)}>
                    <PanelTopOpen className="size-3.5" />{tr("returnDisplayTab")}
                  </button>
                )}
                {(hasDisplayMenu || (canExtend && displays.length === 1)) && (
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
                        scrollable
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
                              className={`mr-0.5 rounded-sm p-1 text-light-muted-text hover:bg-red-500/15 hover:text-red-500 dark:text-dark-muted-text dark:hover:text-red-400 ${display.id === selectedDisplay ? "" : "invisible group-hover/tab:visible group-focus-within/tab:visible"}`}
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
                              {display.is_main && <span className="text-amber-600 dark:text-amber-400" aria-label={tr("primary")}>★</span>}
                              {display.is_virtual && (
                                <span aria-label={tr("virtual")}
                                  className="inline-flex h-4 min-w-4 items-center justify-center rounded-full border border-zinc-400/50 bg-zinc-400/10 px-1 font-mono text-[10px] leading-none">
                                  V
                                </span>
                              )}
                              <span className="max-w-[104px] truncate">{displayLabel(display) || index + 1}</span>
                            </span>
                          ),
                        }))}
                      />
                    </div>
                    {(canExtend || displayBusy) && (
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

                <button
                  ref={shortcutsBtnRef}
                  type="button"
                  aria-expanded={shortcutsOpen}
                  aria-haspopup="menu"
                  onClick={() => {
                    setOpenMenu(shortcutsOpen ? null : "shortcuts");
                  }}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium ${
                    shortcutsOpen ? "bg-light-surface-subtle dark:bg-dark-surface-subtle" : ""
                  }`}
                >
                  <Keyboard className="w-3.5 h-3.5" />
                  <span>{tr("shortcuts")}</span>
                  <ChevronDown
                    className={`w-3 h-3 opacity-70 transition-transform ${shortcutsOpen ? "rotate-180" : ""}`}
                  />
                </button>
              </>
            )}

            {!viewOnly && canReceiveClip && clipMode !== "off" && (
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
                    : audioKbps
                      ? tr("muteRemoteAudio")
                      : tr("enabledWaitingForRemoteAudio")
                  : audioHint || tr("enableRemoteAudio")
              }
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
                data-tip={
                  micOn ? tr("disableMicrophoneForwarding") : tr("microphoneHelp")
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
                <span>{tr("microphone")}</span>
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

            {needsLockGesture && !pointerLocked && connState === "connected" && (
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
                ?
              </button>
              <button
                type="button"
                data-tip={hudExpanded ? tr("collapseToolsAndQualitySettings") : tr("expandToolsAndQualitySettings")}
                aria-label={hudExpanded ? tr("collapseToolsAndQualitySettings") : tr("expandToolsAndQualitySettings")}
                aria-expanded={hudExpanded}
                onClick={() => setHudExpanded((v) => !v)}
                className="inline-flex items-center justify-center w-7 h-7 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
              >
                {hudExpanded ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
              </button>

              <span className="mx-2 h-5 border-l border-current opacity-30" />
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
              {!viewOnly && displays.length > 1 && <> · {isApplePlatform() ? "⌃⌥D" : "Ctrl+Alt+D"} {tr("nextDisplay")}</>}
              {navigator.maxTouchPoints > 0 && <> · {tr("touchKeysShortcut")}</>}
            </div>
          )}
          {hudExpanded && (
            <div className="flex flex-col gap-2 pt-2 border-t border-light-border dark:border-dark-border text-[12px] text-light-muted-text dark:text-dark-muted-text animate-panel-enter">
              <div className="hud-tools">
                <div role="group" aria-label={tr("quickTools")}>
                  <small>{tr("quickTools")}</small>
                  <button
                    type="button"
                    onClick={() => {
                      onSyncClipboard();
                      setHudExpanded(false);
                    }}
                    disabled={clipMode === "off"}
                    data-tip={clipMode === "off" ? tr("clipboardSyncIsOff") : tr("sendLocalTextToRemoteDevice")}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                      clipMode === "off"
                        ? "text-light-muted-text dark:text-dark-muted-text opacity-50 cursor-not-allowed"
                        : "hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                    }`}
                  >
                    <ClipboardCheck className="w-3.5 h-3.5" />
                    <span>{tr("clipboard")}</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      onTypeClipboard();
                      setHudExpanded(false);
                    }}
                    data-tip={tr("typeClipboardHelp")}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium"
                  >
                    <ClipboardType className="w-3.5 h-3.5" />
                    <span>{tr("typeText")}</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      onCaptureScreenshot();
                      setHudExpanded(false);
                    }}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium"
                  >
                    <Camera className="w-3.5 h-3.5" />
                    <span>{tr("screenshot")}</span>
                  </button>
                  <input
                    ref={fileInputRef}
                    type="file"
                    multiple
                    className="hidden"
                    onChange={(e) => {
                      if (e.target.files && e.target.files.length > 0) {
                        onSendFiles(e.target.files);
                        setHudExpanded(false);
                        e.target.value = "";
                      }
                    }}
                  />
                  <button
                    type="button"
                    disabled={connState !== "connected"}
                    data-tip={tr("sendFilesHint", MAX_TRANSFER_FILE_MB)}
                    onClick={() => fileInputRef.current?.click()}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                      connState !== "connected"
                        ? "text-light-muted-text dark:text-dark-muted-text opacity-50 cursor-not-allowed"
                        : "hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                    }`}
                  >
                    <Upload className="w-3.5 h-3.5" />
                    <span>{tr("sendFiles")}</span>
                  </button>
                  {(["files", "terminal"] as const).map((tool) => (
                    <button
                      key={tool}
                      type="button"
                      disabled={connState !== "connected"}
                      data-tip={tool === "files" ? tr("fileBrowserHint", MAX_TRANSFER_FILE_MB) : undefined}
                      onClick={() => {
                        onOpenTool(tool);
                        setHudExpanded(false);
                      }}
                      className="inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors disabled:opacity-50 disabled:cursor-not-allowed enabled:hover:bg-light-surface-subtle dark:enabled:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                    >
                      {tool === "files" ? <FolderOpen className="size-3.5" /> : <Terminal className="size-3.5" />}
                      <span>{tr(tool === "files" ? "fileManager" : "remoteTerminal")}</span>
                    </button>
                  ))}
                </div>
                <div role="group" aria-label={tr("displayLabel")}>
                  <small>{tr("displayLabel")}</small>
                  <button
                    type="button"
                    disabled={connState !== "connected"}
                    data-tip={tr("refreshVideoHint")}
                    onClick={() => {
                      onRefreshStream();
                      setHudExpanded(false);
                    }}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                      connState !== "connected"
                        ? "text-light-muted-text dark:text-dark-muted-text opacity-50 cursor-not-allowed"
                        : "hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                    }`}
                  >
                    <RefreshCw className="w-3.5 h-3.5" />
                    <span>{tr("refreshVideo")}</span>
                  </button>
                  <button
                    type="button"
                    data-tip={showMetrics ? tr("hideMetricsHint") : tr("showMetricsHint")} data-tip-kbd={hudShortcut("I")}
                    onClick={onToggleMetrics}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                      showMetrics
                        ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                        : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                    }`}
                  >
                    <Activity className="w-3.5 h-3.5" />
                    <span>{tr("performance")}</span>
                  </button>
                  {(navigator.maxTouchPoints > 0 || touchBarOpen) && (
                    <button
                      type="button"
                      data-tip={touchBarOpen ? tr("hideTouchShortcuts") : tr("showVirtualKeysHint")}
                      onClick={onToggleTouchBar}
                      className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                        touchBarOpen
                          ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                          : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                      }`}
                    >
                      <Smartphone className="w-3.5 h-3.5" />
                      <span>{tr("virtualKeys")}</span>
                    </button>
                  )}
                  <button
                    type="button"
                    data-tip={tr("chromaHelp")}
                    onClick={onToggleChroma444}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                      chroma444
                        ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                        : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                    }`}
                  >
                    <span>{tr("label444Text")}</span>
                  </button>
                </div>
                <div role="group" aria-label={tr("powerControls")}>
                  <small>{tr("powerControls")}</small>
                  <button
                    type="button"
                    disabled={connState !== "connected"}
                    data-tip={tr("privacyModeHelp")}
                    onClick={onTogglePrivacyBlackout}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                      privacyBlackout
                        ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                        : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                    }`}
                  >
                    <ShieldOff className="w-3.5 h-3.5" />
                    <span>{tr("blankScreen")}</span>
                  </button>
                  <button
                    ref={powerBtnRef}
                    type="button"
                    disabled={connState !== "connected"}
                    aria-expanded={powerOpen}
                    aria-haspopup="menu"
                    data-tip={tr("powerHelp")}
                    onClick={() => {
                      setOpenMenu(powerOpen ? null : "power");
                    }}
                    className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                      connState !== "connected"
                        ? "text-light-muted-text dark:text-dark-muted-text opacity-50 cursor-not-allowed"
                        : powerOpen
                          ? "bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                          : "hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                    }`}
                  >
                    <Power className="w-3.5 h-3.5" />
                    <span>{tr("power")}</span>
                    <ChevronDown
                      className={`w-3 h-3 opacity-70 transition-transform ${powerOpen ? "rotate-180" : ""}`}
                    />
                  </button>
                </div>
              </div>
              <div className="hud-options pt-2 border-t border-light-border/60 dark:border-dark-border/60">
                <div className="flex items-center gap-2">
                  {tr("connectLabel")}
                  <SegmentedControl
                    ariaLabel={tr("connectionMode")}
                    value={transportModePref}
                    onChange={onTransportPrefChange}
                    options={[
                      { value: "auto", label: tr("autoLabel") },
                      { value: "turn", label: "TURN" },
                      { value: "ws-relay", label: tr("wsRelay") },
                    ]}
                  />
                </div>
                <div className="flex items-center gap-2">
                  {tr("mouse")}
                  <SegmentedControl
                    ariaLabel={tr("smartMouse")}
                    value={smartMouse}
                    onChange={onSmartMouseChange}
                    options={[
                      { value: "auto", label: tr("autoLabel") },
                      { value: "relative", label: tr("relative") },
                      { value: "absolute", label: tr("absolute") },
                    ]}
                  />
                </div>
                {onCursorModeChange && (
                  <div className="flex items-center gap-2">
                    {tr("cursorMode")}
                    <SegmentedControl
                      ariaLabel={tr("cursorMode")}
                      value={hiddenCursor ? "hidden" : remoteCursorMode ? "remote" : "local"}
                      onChange={onCursorModeChange}
                      options={[
                        { value: "local", label: tr("cursorLocal") },
                        { value: "remote", label: tr("cursorRemote"), tip: tr("remoteCursorHelp") },
                        { value: "hidden", label: tr("cursorHidden"), tip: tr("hideStreamCursorHelp") },
                      ]}
                    />
                  </div>
                )}
                <div className="flex items-center gap-2">
                  <span>{tr("quality")}{applied && <small>{applied.bitrate / 1000} Mbps</small>}</span>
                  <SegmentedControl
                    ariaLabel={tr("qualityPreset")}
                    value={applied?.quality ?? null}
                    onChange={onQualityChange}
                    options={QUALITY_OPTIONS}
                  />
                </div>
                <div className="flex items-center gap-2">
                  <span>
                    {tr("frameRate")}<small>{applied ? tr("limit", applied.fps) : tr("pending")}</small>
                  </span>
                  <SegmentedControl
                    ariaLabel={tr("frameRateLimit")}
                    value={applied?.fps === 60 || applied?.fps === 120 || applied?.fps === 144 ? applied.fps : null}
                    onChange={onFpsCapChange}
                    options={(mode === "desktop" ? ([60, 120, 144] as const) : ([60, 120] as const))
                      .filter(
                        (value) =>
                          value === 60 || !activeDisplay?.refresh_rate || value <= activeDisplay.refresh_rate + 5,
                      )
                      .map((value) => ({
                        value,
                        label: String(value),
                        mono: true,
                      }))}
                  />
                </div>
              </div>
            </div>
          )}
        </div>
      )}

      {shortcutsOpen && !hudCollapsed && (
        <ShortcutsMenu
          menuRef={shortcutsMenuRef}
          deviceOs={deviceOs}
          onSendShortcut={onSendShortcut}
          onClose={() => setOpenMenu(null)}
        />
      )}

      {displaysOpen && !hudCollapsed && (contextDisplay != null || creatingDisplay || hasDisplayMenu) && (
        <DisplaysMenu
          menuRef={displaysMenuRef}
          displays={displays}
          activeDisplayId={selectedDisplay}
          contextDisplayId={contextDisplay}
          busy={displayBusy}
          onSelectDisplay={selectDisplay}
          onOpenDisplayWindow={onOpenDisplayWindow}
          onDisplayMode={onDisplayMode}
          onCreateDisplay={creatingDisplay ? onExtendDisplay : undefined}
          canStopViewing={visibleDisplays.length > 1}
          hiddenDisplayIds={hiddenDisplayIds}
          onStopViewing={onStopViewing}
          onRemoveDisplay={requestRemoveDisplay}
          onClose={() => setOpenMenu(null)}
        />
      )}

      {removeDisplay && <ConfirmDialog open danger confirmOnEnter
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

      {powerOpen && !hudCollapsed && (
        <PowerMenu menuRef={powerMenuRef} onPowerAction={onPowerAction} onClose={() => setOpenMenu(null)} />
      )}

      {tearOffReady && <div role="status" className="pointer-events-none rounded bg-black/80 px-2 py-1 text-xs text-white">{tr("releaseToOpenDisplay")}</div>}
      {toast && (
        <div className="bg-light-surface/90 dark:bg-dark-surface/90 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface text-[12px] px-3 py-1 rounded-full pointer-events-none animate-toast-enter">
          {toast}
        </div>
      )}
    </header>
  );
}
