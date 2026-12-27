import type { RefObject } from "react";
import {
  Activity,
  Camera,
  ChevronDown,
  ClipboardCheck,
  ClipboardType,
  FolderOpen,
  LoaderCircle,
  Power,
  RefreshCw,
  ShieldOff,
  Smartphone,
  Terminal,
  Upload,
} from "lucide-react";
import { tr } from "../../i18n/index.ts";
import { primaryShortcut } from "../../lib/platform";
import { ControllerPreferences, FPS_CAPS, isFpsCap, QUALITY_OPTIONS, SmartMouseMode } from "../../lib/prefs";
import { MAX_TRANSFER_FILE_MB } from "../../lib/product";
import type { QuickTool } from "../../lib/toolWindow";
import type { RemoteDisplay } from "../../lib/displayWindows";
import { SegmentedControl } from "../ui";

export interface StreamHudExpandedPanelProps {
  viewOnly: boolean;
  fixedProfile: boolean;
  connState: "connecting" | "connected" | "error";
  clipMode: string;
  showMetrics: boolean;
  touchBarOpen: boolean;
  chroma444: boolean;
  chromaPending: boolean;
  privacyBlackout: boolean;
  privacyPending: boolean;
  privacyIncomplete: boolean;
  powerOpen: boolean;
  powerBtnRef: RefObject<HTMLButtonElement>;
  fileInputRef: RefObject<HTMLInputElement>;
  transportModePref: ControllerPreferences["transportMode"];
  smartMouse: SmartMouseMode;
  remoteCursorMode: boolean;
  hiddenCursor: boolean;
  activeDisplay?: RemoteDisplay;
  applied: {
    quality: ControllerPreferences["quality"] | null;
    fps: number;
    bitrate: number;
  } | null;
  onCloseExpanded: () => void;
  onSyncClipboard: () => void;
  onTypeClipboard: () => void;
  onCaptureScreenshot: () => void;
  onSendFiles: (files: FileList) => void;
  onOpenTool: (tool: QuickTool) => void;
  onRefreshStream: () => void;
  onToggleMetrics: () => void;
  onToggleTouchBar: () => void;
  onToggleChroma444: () => void;
  onTogglePrivacyBlackout: () => void;
  onTogglePowerMenu: () => void;
  onTransportPrefChange: (next: ControllerPreferences["transportMode"]) => void;
  onSmartMouseChange: (next: SmartMouseMode) => void;
  onCursorModeChange?: (mode: "local" | "remote" | "hidden") => void;
  onQualityChange: (q: ControllerPreferences["quality"]) => void;
  onFpsCapChange: (f: ControllerPreferences["fpsCap"]) => void;
}

export function StreamHudExpandedPanel({
  viewOnly,
  fixedProfile,
  connState,
  clipMode,
  showMetrics,
  touchBarOpen,
  chroma444,
  chromaPending,
  privacyBlackout,
  privacyPending,
  privacyIncomplete,
  powerOpen,
  powerBtnRef,
  fileInputRef,
  transportModePref,
  smartMouse,
  remoteCursorMode,
  hiddenCursor,
  activeDisplay,
  applied,
  onCloseExpanded,
  onSyncClipboard,
  onTypeClipboard,
  onCaptureScreenshot,
  onSendFiles,
  onOpenTool,
  onRefreshStream,
  onToggleMetrics,
  onToggleTouchBar,
  onToggleChroma444,
  onTogglePrivacyBlackout,
  onTogglePowerMenu,
  onTransportPrefChange,
  onSmartMouseChange,
  onCursorModeChange,
  onQualityChange,
  onFpsCapChange,
}: StreamHudExpandedPanelProps) {
  return (
    <div className="flex flex-col gap-2 pt-2 border-t border-light-border dark:border-dark-border text-[12px] text-light-muted-text dark:text-dark-muted-text animate-panel-enter">
      <div className="hud-tools">
        {!viewOnly && (
          <div role="group" aria-label={tr("quickTools")}>
            <small>{tr("quickTools")}</small>
            <button
              type="button"
              onClick={() => {
                onSyncClipboard();
                onCloseExpanded();
              }}
              disabled={connState !== "connected" || clipMode === "off"}
              data-tip={clipMode === "off" ? tr("clipboardSyncIsOff") : tr("sendLocalTextToRemoteDevice")}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                connState !== "connected" || clipMode === "off"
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
                onCloseExpanded();
              }}
              data-tip={tr("typeClipboardHelp")}
              disabled={connState !== "connected"}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-sm disabled:opacity-50 disabled:cursor-not-allowed enabled:hover:bg-light-surface-subtle dark:enabled:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium"
            >
              <ClipboardType className="w-3.5 h-3.5" />
              <span>{tr("typeText")}</span>
            </button>
            <input
              ref={fileInputRef}
              type="file"
              multiple
              className="hidden"
              onChange={(e) => {
                if (e.target.files && e.target.files.length > 0) {
                  onSendFiles(e.target.files);
                  onCloseExpanded();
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
                  onCloseExpanded();
                }}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-sm text-[12px] font-medium transition-colors disabled:opacity-50 disabled:cursor-not-allowed enabled:hover:bg-light-surface-subtle dark:enabled:hover:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
              >
                {tool === "files" ? <FolderOpen className="size-3.5" /> : <Terminal className="size-3.5" />}
                <span>{tr(tool === "files" ? "fileManager" : "remoteTerminal")}</span>
              </button>
            ))}
          </div>
        )}
        <div role="group" aria-label={tr("displayLabel")}>
          <small>{tr("displayLabel")}</small>
          <button
            type="button"
            disabled={connState !== "connected"}
            onClick={() => {
              onCaptureScreenshot();
              onCloseExpanded();
            }}
            className="inline-flex items-center gap-1 px-2 py-1 rounded-sm text-light-on-surface dark:text-dark-on-surface text-[12px] font-medium disabled:opacity-50 disabled:cursor-not-allowed enabled:hover:bg-light-surface-subtle dark:enabled:hover:bg-dark-surface-subtle"
          >
            <Camera className="w-3.5 h-3.5" />
            <span>{tr("screenshot")}</span>
          </button>
          <button
            type="button"
            disabled={connState !== "connected"}
            data-tip={tr("refreshVideoHint")}
            onClick={() => {
              onRefreshStream();
              onCloseExpanded();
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
            data-tip={showMetrics ? tr("hideMetricsHint") : tr("showMetricsHint")}
            data-tip-kbd={primaryShortcut("I", true)}
            aria-pressed={showMetrics}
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
          {!viewOnly && (navigator.maxTouchPoints > 0 || touchBarOpen) && (
            <button
              type="button"
              data-tip={touchBarOpen ? tr("hideTouchShortcuts") : tr("showVirtualKeysHint")}
              aria-expanded={touchBarOpen}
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
          {!fixedProfile && <button
            type="button"
            aria-pressed={chroma444}
            aria-busy={chromaPending}
            disabled={connState !== "connected" || chromaPending}
            data-tip={tr(chromaPending ? "pending" : "chromaHelp")}
            onClick={onToggleChroma444}
            className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
              chroma444
                ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
            }`}
          >
            {chromaPending && <LoaderCircle aria-hidden="true" className="size-3 animate-spin" />}
            <span>{tr("label444Text")}</span>
          </button>}
        </div>
        {!viewOnly && (
          <div role="group" aria-label={tr("powerControls")}>
            <small>{tr("powerControls")}</small>
            <button
              type="button"
              disabled={connState !== "connected" || privacyPending}
              aria-pressed={privacyBlackout}
              aria-busy={privacyPending}
              data-tip={tr(privacyPending ? "privacyWaiting" : privacyIncomplete ? (privacyBlackout ? "privacyPartial" : "privacyUnconfirmed") : "privacyModeHelp")}
              onClick={onTogglePrivacyBlackout}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-sm border text-[12px] font-medium transition-colors ${
                privacyIncomplete
                  ? "border-destructive/40 text-destructive"
                  : privacyBlackout
                  ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                  : "border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
              }`}
            >
              <ShieldOff className="w-3.5 h-3.5" />
              <span>{tr(privacyPending ? "privacyWaiting" : privacyBlackout ? "restoreScreen" : "blankScreen")}</span>
            </button>
            <button
              ref={powerBtnRef}
              type="button"
              disabled={connState !== "connected"}
              aria-expanded={powerOpen}
              aria-haspopup="menu"
              data-tip={tr("powerHelp")}
              onClick={onTogglePowerMenu}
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
        )}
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
        {!viewOnly && (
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
        )}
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
        {fixedProfile ? (
          <div className="flex items-center gap-2">
            {tr("sharedVideoProfile")}
            <small>{applied ? `${applied.fps} FPS · ${applied.bitrate / 1000} Mbps` : tr("pending")}</small>
          </div>
        ) : <>
        <div className="flex items-center gap-2">
          <span>
            {tr("quality")}
            {applied && <small>{applied.bitrate / 1000} Mbps</small>}
          </span>
          <SegmentedControl
            ariaLabel={tr("qualityPreset")}
            value={applied?.quality ?? null}
            onChange={onQualityChange}
            options={QUALITY_OPTIONS}
          />
        </div>
        <div className="flex items-center gap-2">
          <span>
            {tr("frameRate")}
            <small>{applied ? tr("limit", applied.fps) : tr("pending")}</small>
          </span>
          <SegmentedControl
            ariaLabel={tr("frameRateLimit")}
            value={isFpsCap(applied?.fps) ? applied.fps : null}
            onChange={onFpsCapChange}
            options={FPS_CAPS
              .filter(
                (value) =>
                  value === applied?.fps || value <= 60 || !activeDisplay?.refresh_rate || value <= activeDisplay.refresh_rate + 5,
              )
              .map((value) => ({
                value,
                label: String(value),
                mono: true,
              }))}
          />
        </div>
        </>}
      </div>
    </div>
  );
}
