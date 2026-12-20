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
  Keyboard,
  Maximize2,
  Mic,
  MicOff,
  Monitor,
  Smartphone,
  PhoneOff,
  Power,
  RefreshCw,
  ShieldOff,
  Upload,
  Volume2,
  VolumeX,
} from "lucide-react";
import { ClientMode } from "../../lib/platform";
import { ControllerPreferences, QUALITY_OPTIONS, SmartMouseMode } from "../../lib/prefs";
import { MAX_TRANSFER_FILE_MB } from "../../lib/streamTransfer";
import { SegmentedControl, WindowControls } from "../ui";
import { DisplaysMenu, PowerMenu, RemoteDisplay, ShortcutsMenu } from "./StreamHudMenus";

export type { RemoteDisplay } from "./StreamHudMenus";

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
  onToggleRemoteCursor: () => void;
  chroma444: boolean;
  onToggleChroma444: () => void;
  privacyBlackout: boolean;
  onTogglePrivacyBlackout: () => void;
  onOpenFileBrowser: () => void;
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
  onToggleRemoteCursor,
  chroma444,
  onToggleChroma444,
  privacyBlackout,
  onTogglePrivacyBlackout,
  onOpenFileBrowser,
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
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [shortcutsPos, setShortcutsPos] = useState<{ top: number; left: number } | null>(null);
  const shortcutsBtnRef = useRef<HTMLButtonElement | null>(null);
  const shortcutsMenuRef = useRef<HTMLDivElement | null>(null);
  const [displaysOpen, setDisplaysOpen] = useState(false);
  const [displaysPos, setDisplaysPos] = useState<{ top: number; left: number } | null>(null);
  const displaysBtnRef = useRef<HTMLButtonElement | null>(null);
  const displaysMenuRef = useRef<HTMLDivElement | null>(null);
  const [powerOpen, setPowerOpen] = useState(false);
  const [powerPos, setPowerPos] = useState<{ top: number; left: number } | null>(null);
  const powerBtnRef = useRef<HTMLButtonElement | null>(null);
  const powerMenuRef = useRef<HTMLDivElement | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!shortcutsOpen && !displaysOpen && !powerOpen) return;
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
      if (
        powerOpen &&
        !powerBtnRef.current?.contains(target) &&
        !powerMenuRef.current?.contains(target)
      ) {
        setPowerOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setShortcutsOpen(false);
        setDisplaysOpen(false);
        setPowerOpen(false);
      }
    };
    window.addEventListener("mousedown", onDown);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [shortcutsOpen, displaysOpen, powerOpen]);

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

            {viewOnly ? (
              <span className="px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[11px] font-medium text-light-muted-text dark:text-dark-muted-text">
                仅观看模式
              </span>
            ) : (
              <>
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
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium ${
                    displaysOpen ? "bg-light-surface-subtle dark:bg-dark-surface-subtle" : ""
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
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium ${
                    shortcutsOpen ? "bg-light-surface-subtle dark:bg-dark-surface-subtle" : ""
                  }`}
                >
                  <Keyboard className="w-3.5 h-3.5" />
                  <span>快捷键</span>
                  <ChevronDown className={`w-3 h-3 opacity-70 transition-transform ${shortcutsOpen ? "rotate-180" : ""}`} />
                </button>
              </>
            )}

            {!viewOnly && canReceiveClip && clipMode !== "off" && (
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
                  : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
              }`}
            >
              {audioOn ? <Volume2 className="w-3.5 h-3.5" /> : <VolumeX className="w-3.5 h-3.5" />}
              <span>声音</span>
            </button>

            {!viewOnly && (
              <button
                type="button"
                disabled={connState !== "connected"}
                title={micOn ? "点击关闭麦克风透传" : "开启麦克风透传到远端（装有 VB-Cable / BlackHole 时自动优先接入）"}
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
                <span>麦克风</span>
              </button>
            )}

            <button
              type="button"
              onClick={onToggleFullscreen}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium"
            >
              <Maximize2 className="w-3.5 h-3.5" />
              <span>全屏</span>
            </button>

            <button
              type="button"
              title="隐藏顶部菜单栏 (Ctrl/Cmd+Shift+H)"
              onClick={() => onHudCollapsedChange(true)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface text-[12px] font-medium"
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
              className="inline-flex items-center justify-center w-7 h-7 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
            >
              {hudExpanded ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
            </button>

            <button
              type="button"
              onClick={onDisconnect}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-error-surface dark:bg-hud-danger-bg border border-error-border dark:border-hud-danger/30 text-error-text dark:text-hud-danger text-[12px] font-medium hover:opacity-90"
            >
              <PhoneOff className="w-3.5 h-3.5" />
              <span>断开</span>
            </button>
            {mode === "desktop" && <WindowControls />}
          </div>

          {hudExpanded && (
            <div className="flex flex-col gap-2 pt-2 border-t border-light-border dark:border-dark-border text-[12px] text-light-muted-text dark:text-dark-muted-text animate-panel-enter">
              <div className="flex flex-wrap items-center gap-1.5">
                <button
                  type="button"
                  onClick={onSyncClipboard}
                  disabled={clipMode === "off"}
                  title={clipMode === "off" ? "剪贴板同步已关闭" : "发送本地文本到远端"}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                    clipMode === "off"
                      ? "text-light-muted-text dark:text-dark-muted-text opacity-50 cursor-not-allowed"
                      : "hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                  }`}
                >
                  <ClipboardCheck className="w-3.5 h-3.5" />
                  <span>剪贴板</span>
                </button>
                <button
                  type="button"
                  onClick={onTypeClipboard}
                  title="将本地剪贴板内容模拟为键盘逐字输入（适用于锁屏框、密码框等无法粘贴场景）"
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium"
                >
                  <ClipboardType className="w-3.5 h-3.5" />
                  <span>模拟键入</span>
                </button>
                <button
                  type="button"
                  title="保存当前远端画面截图"
                  onClick={onCaptureScreenshot}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium"
                >
                  <Camera className="w-3.5 h-3.5" />
                  <span>截图</span>
                </button>
                <input
                  ref={fileInputRef}
                  type="file"
                  multiple
                  className="hidden"
                  onChange={(e) => {
                    if (e.target.files && e.target.files.length > 0) {
                      onSendFiles(e.target.files);
                      e.target.value = "";
                    }
                  }}
                />
                <button
                  type="button"
                  disabled={connState !== "connected"}
                  title={`选择文件发送到远端 Downloads/XDesk（也支持直接拖拽，单个最大 ${MAX_TRANSFER_FILE_MB} MB）`}
                  onClick={() => fileInputRef.current?.click()}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                    connState !== "connected"
                      ? "text-light-muted-text dark:text-dark-muted-text opacity-50 cursor-not-allowed"
                      : "hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                  }`}
                >
                  <Upload className="w-3.5 h-3.5" />
                  <span>传文件</span>
                </button>
                <button
                  type="button"
                  disabled={connState !== "connected"}
                  title="请求关键帧并重启远端画面采集"
                  onClick={onRefreshStream}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                    connState !== "connected"
                      ? "text-light-muted-text dark:text-dark-muted-text opacity-50 cursor-not-allowed"
                      : "hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                  }`}
                >
                  <RefreshCw className="w-3.5 h-3.5" />
                  <span>刷新画面</span>
                </button>
                <button
                  type="button"
                  title={showMetrics ? "隐藏性能监控面板 (Ctrl/Cmd+Shift+I)" : "显示性能监控面板 (Ctrl/Cmd+Shift+I)"}
                  onClick={onToggleMetrics}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                    showMetrics
                      ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                      : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                  }`}
                >
                  <Activity className="w-3.5 h-3.5" />
                  <span>性能</span>
                </button>
                <button
                  type="button"
                  title={touchBarOpen ? "隐藏触控快捷虚拟按键栏" : "显示触控快捷虚拟按键栏与软键盘输入"}
                  onClick={onToggleTouchBar}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                    touchBarOpen
                      ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                      : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                  }`}
                >
                  <Smartphone className="w-3.5 h-3.5" />
                  <span>虚拟按键</span>
                </button>
                <button
                  type="button"
                  title="开启后由远端绘制光标并隐藏本地鼠标，避免拖动窗口时出现双鼠标"
                  onClick={onToggleRemoteCursor}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                    remoteCursorMode
                      ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                      : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                  }`}
                >
                  <span>远端光标</span>
                </button>
                <button
                  type="button"
                  title="开启 4:4:4 全色度采样以提升代码与细小文字锐度（高带宽推荐，不支持时自动回退 4:2:0）"
                  onClick={onToggleChroma444}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                    chroma444
                      ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                      : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                  }`}
                >
                  <span>4:4:4 文字</span>
                </button>
                <button
                  type="button"
                  disabled={connState !== "connected"}
                  title={`浏览远端目录、下载远端文件或上传到指定文件夹（最大 ${MAX_TRANSFER_FILE_MB} MB）`}
                  onClick={onOpenFileBrowser}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                    connState !== "connected"
                      ? "text-light-muted-text dark:text-dark-muted-text opacity-50 cursor-not-allowed"
                      : "hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                  }`}
                >
                  <FolderOpen className="w-3.5 h-3.5" />
                  <span>文件管理</span>
                </button>
                <button
                  type="button"
                  disabled={connState !== "connected"}
                  title="使远端物理屏幕变黑以保护隐私，远程操控不受影响（支持 Windows / macOS / Linux X11）"
                  onClick={onTogglePrivacyBlackout}
                  className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                    privacyBlackout
                      ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                      : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                  }`}
                >
                  <ShieldOff className="w-3.5 h-3.5" />
                  <span>隐私黑屏</span>
                </button>
                <button
                  ref={powerBtnRef}
                  type="button"
                  disabled={connState !== "connected"}
                  aria-expanded={powerOpen}
                  aria-haspopup="menu"
                  title="远端锁屏、睡眠、重启或关机"
                  onClick={() => {
                    if (!powerOpen) {
                      const rect = powerBtnRef.current?.getBoundingClientRect();
                      if (rect) {
                        setPowerPos({ top: rect.bottom + 6, left: rect.left });
                      }
                    }
                    setPowerOpen((v) => !v);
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
                  <span>电源</span>
                  <ChevronDown className={`w-3 h-3 opacity-70 transition-transform ${powerOpen ? "rotate-180" : ""}`} />
                </button>
              </div>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-2 pt-2 border-t border-light-border/60 dark:border-dark-border/60">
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
                    options={QUALITY_OPTIONS}
                  />
                </div>
                <div className="flex items-center gap-2">
                  {applied ? `上限 ${applied.fps} FPS` : "待主机确认"}
                  <SegmentedControl
                    ariaLabel="帧率上限"
                    value={applied?.fps === 60 || applied?.fps === 120 || applied?.fps === 144 ? applied.fps : null}
                    onChange={onFpsCapChange}
                    options={(mode === "desktop" ? ([60, 120, 144] as const) : ([60, 120] as const))
                      .filter((value) => value === 60 || !activeDisplay?.refresh_rate || value <= activeDisplay.refresh_rate + 5)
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

      {shortcutsOpen && shortcutsPos && !hudCollapsed && (
        <ShortcutsMenu
          menuRef={shortcutsMenuRef}
          pos={shortcutsPos}
          deviceOs={deviceOs}
          onSendShortcut={onSendShortcut}
          onClose={() => setShortcutsOpen(false)}
        />
      )}

      {displaysOpen && displaysPos && !hudCollapsed && displays.length > 0 && (
        <DisplaysMenu
          menuRef={displaysMenuRef}
          pos={displaysPos}
          displays={displays}
          activeDisplayId={activeDisplayId}
          onSelectDisplay={onSelectDisplay}
          onOpenDisplayWindow={onOpenDisplayWindow}
          onClose={() => setDisplaysOpen(false)}
        />
      )}

      {powerOpen && powerPos && !hudCollapsed && (
        <PowerMenu
          menuRef={powerMenuRef}
          pos={powerPos}
          onPowerAction={onPowerAction}
          onClose={() => setPowerOpen(false)}
        />
      )}

      {toast && (
        <div className="bg-light-surface/90 dark:bg-dark-surface/90 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface text-[12px] px-3 py-1 rounded-full pointer-events-none animate-toast-enter">
          {toast}
        </div>
      )}
    </header>
  );
}
