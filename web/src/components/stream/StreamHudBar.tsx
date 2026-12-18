import { useEffect, useRef, useState } from "react";
import {
  Activity,
  Camera,
  ChevronDown,
  ChevronUp,
  ClipboardCheck,
  EyeOff,
  Keyboard,
  Maximize2,
  Monitor,
  PhoneOff,
  Volume2,
  VolumeX,
} from "lucide-react";
import { ClientMode } from "../../lib/platform";
import { ControllerPreferences, SmartMouseMode } from "../../lib/prefs";
import { SegmentedControl } from "../ui";

export interface RemoteDisplay {
  id: number;
  name: string;
  width: number;
  height: number;
  refresh_rate: number;
  is_main: boolean;
  is_virtual: boolean;
}

interface StreamHudBarProps {
  mode: ClientMode;
  deviceName: string;
  connState: "connecting" | "connected" | "error";
  hudCollapsed: boolean;
  onHudCollapsedChange: (v: boolean) => void;
  displays: RemoteDisplay[];
  activeDisplayId: number | null;
  onSelectDisplay: (id: number) => void;
  onSendShortcut: (combo: string) => void;
  clipMode: string;
  canReceiveClip: boolean;
  onSyncClipboard: () => void;
  onReceiveClipboard: () => void;
  audioOn: boolean;
  audioFailed?: boolean;
  audioKbps?: number | null;
  audioHint: string;
  onToggleAudio: () => void;
  onToggleFullscreen: () => void;
  onCaptureScreenshot: () => void;
  showMetrics: boolean;
  onToggleMetrics: () => void;
  onDisconnect: () => void;
  transportModePref: ControllerPreferences["transportMode"];
  onTransportPrefChange: (next: ControllerPreferences["transportMode"]) => void;
  smartMouse: SmartMouseMode;
  onSmartMouseChange: (next: SmartMouseMode) => void;
  remoteCursorMode: boolean;
  onToggleRemoteCursor: () => void;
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

export function StreamHudBar({
  mode,
  deviceName,
  connState,
  hudCollapsed,
  onHudCollapsedChange,
  displays,
  activeDisplayId,
  onSelectDisplay,
  onSendShortcut,
  clipMode,
  canReceiveClip,
  onSyncClipboard,
  onReceiveClipboard,
  audioOn,
  audioFailed,
  audioKbps,
  audioHint,
  onToggleAudio,
  onToggleFullscreen,
  onCaptureScreenshot,
  showMetrics,
  onToggleMetrics,
  onDisconnect,
  transportModePref,
  onTransportPrefChange,
  smartMouse,
  onSmartMouseChange,
  remoteCursorMode,
  onToggleRemoteCursor,
  applied,
  onQualityChange,
  onFpsCapChange,
  toast,
  needsLockGesture,
  pointerLocked,
}: StreamHudBarProps) {
  const [hudExpanded, setHudExpanded] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [shortcutsPos, setShortcutsPos] = useState<{ top: number; left: number } | null>(null);
  const shortcutsBtnRef = useRef<HTMLButtonElement | null>(null);
  const shortcutsMenuRef = useRef<HTMLDivElement | null>(null);
  const [displaysOpen, setDisplaysOpen] = useState(false);
  const [displaysPos, setDisplaysPos] = useState<{ top: number; left: number } | null>(null);
  const displaysBtnRef = useRef<HTMLButtonElement | null>(null);
  const displaysMenuRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!shortcutsOpen && !displaysOpen) return;
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (
        shortcutsOpen &&
        !shortcutsBtnRef.current?.contains(target) &&
        !shortcutsMenuRef.current?.contains(target)
      ) {
        setShortcutsOpen(false);
      }
      if (
        displaysOpen &&
        !displaysBtnRef.current?.contains(target) &&
        !displaysMenuRef.current?.contains(target)
      ) {
        setDisplaysOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setShortcutsOpen(false);
        setDisplaysOpen(false);
      }
    };
    window.addEventListener("mousedown", onDown);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [shortcutsOpen, displaysOpen]);

  const activeDisplay = displays.find((d) => d.id === activeDisplayId);
  const activeDisplayLabel = activeDisplay
    ? `${activeDisplay.name}${displays.length > 1 ? ` (${displays.indexOf(activeDisplay) + 1}/${displays.length})` : ""}`
    : "显示器 —";

  return (
    <header className={`relative z-20 px-4 flex flex-col items-center gap-2 pointer-events-none ${hudCollapsed ? "pt-1.5" : "pt-3"}`}>
      {hudCollapsed ? (
        <div className="pointer-events-auto group pt-0 pb-2 px-6 -mt-1.5 flex flex-col items-center">
          <button
            type="button"
            title="展开控制栏 (Ctrl/Cmd+Shift+H)"
            onClick={(e) => {
              e.stopPropagation();
              onHudCollapsedChange(false);
            }}
            onMouseDown={(e) => e.stopPropagation()}
            onMouseUp={(e) => e.stopPropagation()}
            className="h-5 px-4 rounded-full bg-light-surface/75 dark:bg-dark-surface/75 group-hover:bg-light-surface/95 dark:group-hover:bg-dark-surface/95 backdrop-blur-md border border-light-border/70 dark:border-dark-border/70 text-light-muted-text dark:text-dark-muted-text group-hover:text-light-on-surface dark:group-hover:text-dark-on-surface flex items-center gap-1 transition-all duration-150 opacity-55 group-hover:opacity-100 shadow-sm"
          >
            <ChevronDown className="w-3.5 h-3.5" />
            <span className="text-[11px] font-medium">XDesk</span>
          </button>
        </div>
      ) : (
        <div
          onMouseMove={(e) => e.stopPropagation()}
          onWheel={(e) => e.stopPropagation()}
          className="pointer-events-auto cursor-default bg-light-surface dark:bg-dark-surface max-w-full max-h-[75vh] overflow-auto border border-light-border dark:border-dark-border rounded-lg px-4 py-2 shadow-md flex flex-col gap-2 animate-panel-enter"
          onClick={(e) => e.stopPropagation()}
          onMouseDown={(e) => e.stopPropagation()}
          onMouseUp={(e) => e.stopPropagation()}
        >
          <div className="flex flex-wrap items-center gap-2">
            <div className="flex items-center gap-1.5 pr-2 border-r border-light-border dark:border-dark-border">
              <span className={`w-2 h-2 rounded-full shrink-0 ${connState === "connected" ? "bg-online" : connState === "error" ? "bg-error" : "bg-warning"}`} />
              <span className="max-w-[160px] truncate text-[13px] text-light-on-surface dark:text-dark-on-surface font-semibold" title={deviceName}>
                {deviceName}
              </span>
            </div>

            <button
              ref={displaysBtnRef}
              type="button"
              aria-expanded={displaysOpen}
              aria-haspopup="menu"
              onClick={() => {
                if (!displaysOpen) {
                  const rect = displaysBtnRef.current?.getBoundingClientRect();
                  if (rect) {
                    setDisplaysPos({ top: rect.bottom + 6, left: rect.left });
                  }
                }
                setDisplaysOpen((v) => !v);
              }}
              disabled={!activeDisplay || displays.length < 1}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium ${
                displaysOpen ? "bg-light-border/50 dark:bg-dark-border/50" : ""
              }`}
            >
              <Monitor className="w-3.5 h-3.5" />
              <span>{activeDisplayLabel}</span>
              {displays.length > 1 && (
                <ChevronDown className={`w-3 h-3 opacity-70 transition-transform ${displaysOpen ? "rotate-180" : ""}`} />
              )}
            </button>

            <button
              ref={shortcutsBtnRef}
              type="button"
              aria-expanded={shortcutsOpen}
              aria-haspopup="menu"
              onClick={() => {
                if (!shortcutsOpen) {
                  const rect = shortcutsBtnRef.current?.getBoundingClientRect();
                  if (rect) {
                    setShortcutsPos({ top: rect.bottom + 6, left: rect.left });
                  }
                }
                setShortcutsOpen((v) => !v);
              }}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium ${
                shortcutsOpen ? "bg-light-border/50 dark:bg-dark-border/50" : ""
              }`}
            >
              <Keyboard className="w-3.5 h-3.5" />
              <span>快捷键</span>
              <ChevronDown className={`w-3 h-3 opacity-70 transition-transform ${shortcutsOpen ? "rotate-180" : ""}`} />
            </button>

            {canReceiveClip && clipMode !== "off" && (
              <button
                type="button"
                onClick={onReceiveClipboard}
                className="rounded-sm px-2 py-1 text-[12px] bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
              >
                粘贴远端文本
              </button>
            )}

            <button
              type="button"
              title={
                audioOn
                  ? audioFailed
                    ? "远端音频不可用"
                    : audioKbps
                      ? "点击静音远端声音"
                      : "已开启，等待远端音频"
                  : audioHint || "点击开启远端声音"
              }
              onClick={onToggleAudio}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                audioOn && !audioFailed
                  ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                  : "border-transparent hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-muted-text dark:text-dark-muted-text"
              }`}
            >
              {audioOn ? <Volume2 className="w-3.5 h-3.5" /> : <VolumeX className="w-3.5 h-3.5" />}
              <span>声音</span>
            </button>

            <button
              type="button"
              onClick={onToggleFullscreen}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium"
            >
              <Maximize2 className="w-3.5 h-3.5" />
              <span>全屏</span>
            </button>

            <button
              type="button"
              title="隐藏顶部菜单栏 (Ctrl/Cmd+Shift+H)"
              onClick={() => onHudCollapsedChange(true)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface text-[12px] font-medium"
            >
              <EyeOff className="w-3.5 h-3.5" />
              <span>隐藏</span>
            </button>

            {needsLockGesture && !pointerLocked && connState === "connected" && (
              <span
                title="检测到 3D 视角，点击画面可锁定鼠标"
                className="px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[11px] text-light-muted-text dark:text-dark-muted-text"
              >
                点击锁鼠
              </span>
            )}

            <button
              type="button"
              title={hudExpanded ? "收起更多工具与画质设置" : "展开更多工具与画质设置"}
              aria-label={hudExpanded ? "收起更多工具与画质设置" : "展开更多工具与画质设置"}
              aria-expanded={hudExpanded}
              onClick={() => setHudExpanded((v) => !v)}
              className="inline-flex items-center justify-center w-7 h-7 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-muted-text dark:text-dark-muted-text"
            >
              {hudExpanded ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
            </button>

            <button
              type="button"
              onClick={onDisconnect}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-sm bg-error-surface dark:bg-hud-danger-bg border border-error-border dark:border-hud-danger/30 text-error-text dark:text-hud-danger text-[12px] font-medium hover:opacity-90"
            >
              <PhoneOff className="w-3.5 h-3.5" />
              <span>断开</span>
            </button>
          </div>

          {hudExpanded && (
            <div className="flex flex-wrap items-center justify-between gap-3 pt-2 border-t border-light-border dark:border-dark-border text-[12px] text-light-muted-text dark:text-dark-muted-text animate-panel-enter">
              <div className="flex flex-wrap items-center gap-1.5">
                <button
                  type="button"
                  onClick={onSyncClipboard}
                  disabled={clipMode === "off"}
                  title={clipMode === "off" ? "剪贴板同步已关闭" : "发送本地文本到远端"}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                    clipMode === "off"
                      ? "text-light-muted-text dark:text-dark-muted-text opacity-50 cursor-not-allowed"
                      : "hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-on-surface dark:text-dark-on-surface"
                  }`}
                >
                  <ClipboardCheck className="w-3.5 h-3.5" />
                  <span>剪贴板</span>
                </button>
                <button
                  type="button"
                  title="保存当前远端画面截图"
                  onClick={onCaptureScreenshot}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium"
                >
                  <Camera className="w-3.5 h-3.5" />
                  <span>截图</span>
                </button>
                <button
                  type="button"
                  title={showMetrics ? "隐藏左下角性能监控 (Ctrl/Cmd+Shift+O)" : "显示左下角性能监控 (Ctrl/Cmd+Shift+O)"}
                  onClick={onToggleMetrics}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                    showMetrics
                      ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                      : "border-transparent hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-muted-text dark:text-dark-muted-text"
                  }`}
                >
                  <Activity className="w-3.5 h-3.5" />
                  <span>性能</span>
                </button>
                <button
                  type="button"
                  title="开启后由远端绘制光标并隐藏本地鼠标，避免拖动窗口时出现双鼠标"
                  onClick={onToggleRemoteCursor}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                    remoteCursorMode
                      ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                      : "border-transparent hover:bg-light-border/50 dark:hover:bg-dark-border/50 text-light-muted-text dark:text-dark-muted-text"
                  }`}
                >
                  <span>远端光标</span>
                </button>
              </div>
              <div className="flex items-center gap-2">
                连接
                <SegmentedControl
                  ariaLabel="连接模式"
                  value={transportModePref}
                  onChange={onTransportPrefChange}
                  options={[
                    { value: "auto", label: "自动" },
                    { value: "turn", label: "TURN" },
                    { value: "ws-relay", label: "WS 中转" },
                  ]}
                />
              </div>
              <div className="flex items-center gap-2">
                鼠标
                <SegmentedControl
                  ariaLabel="智能鼠标"
                  value={smartMouse}
                  onChange={onSmartMouseChange}
                  options={[
                    { value: "auto", label: "自动" },
                    { value: "relative", label: "相对" },
                    { value: "absolute", label: "绝对" },
                  ]}
                />
              </div>
              <div className="flex items-center gap-2">
                {applied ? `目标 ${applied.bitrate / 1000} Mbps` : "画质"}
                <SegmentedControl
                  ariaLabel="画质预设"
                  value={applied?.quality ?? null}
                  onChange={onQualityChange}
                  options={[
                    { value: "eco", label: "省流" },
                    { value: "balanced", label: "均衡" },
                    { value: "original", label: "原画" },
                  ]}
                />
              </div>
              <div className="flex items-center gap-2">
                {applied ? `上限 ${applied.fps} FPS` : "待主机确认"}
                <SegmentedControl
                  ariaLabel="帧率上限"
                  value={applied?.fps === 60 || applied?.fps === 120 || applied?.fps === 144 ? applied.fps : null}
                  onChange={onFpsCapChange}
                  options={(mode === "desktop" ? ([60, 120, 144] as const) : ([60, 120] as const)).map((value) => ({
                    value,
                    label: String(value),
                    mono: true,
                  }))}
                />
              </div>
            </div>
          )}
        </div>
      )}

      {shortcutsOpen && shortcutsPos && !hudCollapsed && (
        <div
          ref={shortcutsMenuRef}
          role="menu"
          style={{ top: shortcutsPos.top, left: shortcutsPos.left }}
          onClick={(e) => e.stopPropagation()}
          onMouseDown={(e) => e.stopPropagation()}
          onMouseUp={(e) => e.stopPropagation()}
          onMouseMove={(e) => e.stopPropagation()}
          onWheel={(e) => e.stopPropagation()}
          className="fixed z-30 min-w-[180px] py-1 rounded-lg bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md border border-light-border dark:border-dark-border shadow-lg pointer-events-auto cursor-default animate-modal-enter"
        >
          {(
            [
              { combo: "Ctrl+Alt+Del", label: "Ctrl+Alt+Del", hint: "安全界面" },
              { combo: "Ctrl+Shift+Esc", label: "Ctrl+Shift+Esc", hint: "任务管理器" },
              { combo: "Win", label: "Win", hint: "开始菜单" },
              { combo: "Win+D", label: "Win+D", hint: "显示桌面" },
              { combo: "Alt+Tab", label: "Alt+Tab", hint: "切换窗口" },
              { combo: "PrintScreen", label: "PrintScreen", hint: "截屏" },
            ] as const
          ).map((item) => (
            <button
              key={item.combo}
              type="button"
              role="menuitem"
              onClick={() => {
                onSendShortcut(item.combo);
                setShortcutsOpen(false);
              }}
              className="w-full px-3 py-1.5 flex items-center justify-between gap-4 text-left text-[12px] text-light-on-surface dark:text-dark-on-surface hover:bg-light-border/60 dark:hover:bg-dark-border/60 transition-colors"
            >
              <span className="font-mono font-medium">{item.label}</span>
              <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text">{item.hint}</span>
            </button>
          ))}
        </div>
      )}

      {displaysOpen && displaysPos && !hudCollapsed && displays.length > 0 && (
        <div
          ref={displaysMenuRef}
          role="menu"
          style={{ top: displaysPos.top, left: displaysPos.left }}
          onClick={(e) => e.stopPropagation()}
          onMouseDown={(e) => e.stopPropagation()}
          onMouseUp={(e) => e.stopPropagation()}
          onMouseMove={(e) => e.stopPropagation()}
          onWheel={(e) => e.stopPropagation()}
          className="fixed z-30 min-w-[210px] py-1 rounded-lg bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md border border-light-border dark:border-dark-border shadow-lg pointer-events-auto cursor-default animate-modal-enter"
        >
          {displays.map((d) => {
            const isActive = d.id === activeDisplayId;
            return (
              <button
                key={d.id}
                type="button"
                role="menuitem"
                onClick={() => {
                  onSelectDisplay(d.id);
                  setDisplaysOpen(false);
                }}
                className={`w-full px-3 py-1.5 flex items-center justify-between gap-3 text-left text-[12px] hover:bg-light-border/60 dark:hover:bg-dark-border/60 transition-colors ${
                  isActive
                    ? "text-light-on-surface dark:text-dark-on-surface font-semibold"
                    : "text-light-muted-text dark:text-dark-muted-text"
                }`}
              >
                <div className="flex items-center gap-1.5 min-w-0">
                  <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${isActive ? "bg-online" : "bg-transparent"}`} />
                  <span className="truncate" title={d.name}>
                    {d.name}
                  </span>
                  {d.is_main && (
                    <span className="shrink-0 px-1 py-0.2 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[10px] font-normal">
                      主屏
                    </span>
                  )}
                  {d.is_virtual && (
                    <span className="shrink-0 px-1 py-0.2 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[10px] font-normal">
                      虚拟
                    </span>
                  )}
                </div>
                <span className="font-mono text-[11px] shrink-0 text-light-muted-text dark:text-dark-muted-text">
                  {d.width}×{d.height}
                  {d.refresh_rate > 0 ? `@${d.refresh_rate}` : ""}
                </span>
              </button>
            );
          })}
        </div>
      )}

      {toast && (
        <div className="bg-light-surface/90 dark:bg-dark-surface/90 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface text-[12px] px-3 py-1 rounded-full pointer-events-none animate-toast-enter">
          {toast}
        </div>
      )}
    </header>
  );
}
