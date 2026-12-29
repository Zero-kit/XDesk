import { copyText } from "../lib/copyText";
import type { HostStatus } from "../lib/hostStatus";
import { UpdateDownload } from "./UpdateDownload";
import { useAppUpdater } from "../hooks/useAppUpdater";
import { UpdateModal } from "./UpdateModal";
import { LanguageSelect } from "../i18n/LanguageSelect";
import { tr } from "../i18n/index.ts";
import React, { useEffect, useRef, useState } from "react";
import {
  CircleHelp,
  CircleUserRound,
  LayoutGrid,
  ChevronRight,
  ClipboardList,
  Download,
  Monitor,
  RefreshCw,
  Search,
  Server,
  ShieldCheck,
  SlidersHorizontal,
} from "lucide-react";
import { CommandPalette } from "./CommandPalette";
import { Button, InlineFeedback, WindowControls } from "./ui";
import { ForwardRulesContext, usePortForwardStatus } from "../hooks/usePortForwardStatus";
import { UpdateChannelContext } from "../hooks/useUpdatePolicies";
import { XDeskLogo } from "./XDeskLogo";
import { Device, HealthInfo, isDeviceOnline } from "../lib/api";
import { primaryShortcut, ClientMode, getServerBaseUrl, isApplePlatform, isMacDesktop } from "../lib/platform";
import type { ThemeMode } from "../lib/theme";
import { ThemeControl } from "./ThemeControl";
import { compareSemver, openExternalUrl } from "../lib/updater";
import { ActiveForwards } from "./ActiveForwards";
import { APP_VERSION } from "../lib/product";

export type NavTab = "devices" | "stream-input" | "local-host" | "audit" | "guide" | "account";

const versionLinkClass = "rounded-sm font-mono text-[11px] text-muted-foreground  tabular-nums hover:text-card-foreground hover:underline ";
interface AppShellProps {
  mode: ClientMode;
  onShowTools?: () => void;
  activeTab: NavTab;
  onTabChange: (tab: NavTab, section?: "about") => void;
  theme: ThemeMode;
  onThemeChange: (t: ThemeMode) => void;
  devices: Device[];
  localDeviceId?: string;
  onOpenTool: (device:Device,tool:"files"|"terminal")=>void;
  onConnectDevice: (device: Device) => void;
  health: HealthInfo | null;
  hostState: HostStatus;
  guideNeedsAttention?: boolean;
  children: React.ReactNode;
}

export function AppShell({
  mode,
  onShowTools,
  activeTab,
  onTabChange,
  theme,
  onThemeChange,
  devices,
  localDeviceId = "",
  onOpenTool,
  onConnectDevice,
  health,
  hostState = "unknown",
  guideNeedsAttention,
  children,
}: AppShellProps) {
  const forwards = usePortForwardStatus(mode === "desktop");
  const [cmdOpen, setCmdOpen] = useState(false);
  const update = useAppUpdater(mode, health?.version, cmdOpen);
  const { updateInfo, checkingUpdate, updating, showUpdate, setShowUpdate, policies, channel, updateProgress, updateStatus, backgroundUpdateCheck, updateFailed, updateHint, updateCheckClass, updateErrorDetail, runUpdateCheck, selectUpdateChannel } = update;

  function openAbout() {
    onTabChange("account", "about");
  }

  const compact = Boolean(onShowTools);
  useEffect(() => {
    if (compact) return;
    const onKeyDown = (e: KeyboardEvent) => {
      // Radix owns Escape, including cancellation of IME composition.
      if (e.defaultPrevented || e.isComposing || e.keyCode === 229 || e.altKey || e.shiftKey ||
          e.metaKey === e.ctrlKey || e.key.toLowerCase() !== "k") return;
      if (!cmdOpen && (document.querySelector('[role="dialog"],[role="alertdialog"],[role="menu"],[role="listbox"]') ||
          (e.target instanceof HTMLElement && (e.target.isContentEditable || e.target.matches('textarea,input:not([type="search"])'))))) return;
      e.preventDefault();
      if (!e.repeat) setCmdOpen(prev => !prev);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [cmdOpen, compact]);

  const navItems: { id: NavTab; shortLabel: string; label: string; icon: React.ReactNode; desktopOnly?: boolean }[] = [
    { id: "devices", label: tr("myDevices"), shortLabel: tr("navDevices"), icon: <Monitor className="w-[18px] h-[18px]" /> },
    { id: "audit", label: tr("auditLog"), shortLabel: tr("navLogs"), icon: <ClipboardList className="w-[18px] h-[18px]" /> },
    { id: "stream-input", label: tr("streamingInput"), shortLabel: tr("navStream"), icon: <SlidersHorizontal className="w-[18px] h-[18px]" /> },
    { id: "local-host", label: tr("hostSettings"), shortLabel: tr("navHost"), icon: <Server className="w-[18px] h-[18px]" />, desktopOnly: true },
    { id: "account", label: tr("accountSecurity"), shortLabel: tr("navAccount"), icon: <ShieldCheck className="w-[18px] h-[18px]" /> },
  ];

  const visibleNav = navItems.filter((n) => (mode === "desktop" ? true : !n.desktopOnly));
  const currentTitle = activeTab === "guide" ? tr("usageGuide") : visibleNav.find((n) => n.id === activeTab)?.label || tr("myDevices");
  const versionMismatch = Boolean(health?.version && health.version !== APP_VERSION);
  const searchShortcut = primaryShortcut("K");
  const mac = isMacDesktop(mode);
  const onlineCount = React.useMemo(() => devices.reduce((n, d) => n + Number(isDeviceOnline(d)), 0), [devices]);
  const serverUrl = getServerBaseUrl();
  const serverInfo = [
    health?.version && `v${health.version}`,
    typeof health?.build_sha256 === "string" && /^[a-f0-9]{64}$/.test(health.build_sha256) && health.build_sha256.slice(0, 8),
    health?.rttMs != null && `${health.rttMs}ms`,
  ].filter(Boolean).join(" · ");
  const serverHost = (() => {
    try {
      return new URL(serverUrl).host;
    } catch {
      return serverUrl;
    }
  })();

  const [copyHint, setCopyHint] = useState<"" | "copied" | "copyPermissionError">("");
  const copyTimer = useRef<number>();
  useEffect(() => () => window.clearTimeout(copyTimer.current), []);

  const copyServerUrl = async () => {
    try {
      await copyText(serverUrl);
      setCopyHint("copied");
    } catch {
      setCopyHint("copyPermissionError");
    }
    window.clearTimeout(copyTimer.current);
    copyTimer.current = window.setTimeout(() => setCopyHint(""), 2000);
  };

  const refreshNotice = mode === "web" && health?.version && compareSemver(health.version.replace(/^v/, ""), APP_VERSION) > 0 && (
    <div className="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-card px-3 py-2 text-sm shadow-sm">
      <span>{tr("guideServerUpdated", health.version.replace(/^v/, ""))}</span>
      <Button variant="primary" onClick={() => window.location.reload()}>{tr("refresh")}</Button>
    </div>
  );

  if (onShowTools) return (
    <div className="flex min-h-dvh flex-col bg-background text-foreground">
      <header className="flex flex-wrap items-center justify-between gap-2 px-3 py-3 sm:px-7 sm:py-4">
        <div className="flex items-center gap-2 text-lg font-semibold tracking-tight">
          <XDeskLogo />XDesk
        </div>
        <nav aria-label={tr("mainNavigation")} className="ml-auto flex items-center gap-1 sm:gap-2">
          <Button variant="ghost" className="px-2" onClick={onShowTools}>
            <LayoutGrid className="size-4" aria-hidden />{tr("firstAllTools")}
          </Button>
          <LanguageSelect />
          <Button variant="ghost" aria-label={tr("accountSecurity")} data-tip={tr("accountSecurity")}
            className="size-8 px-0" onClick={() => onTabChange("account")}>
            <CircleUserRound className="size-5" aria-hidden />
          </Button>
        </nav>
      </header>
      <main className="mx-auto flex w-full max-w-2xl flex-1 flex-col justify-center px-5 pb-6 sm:pb-16">
        {refreshNotice}
        {children}
      </main>
    </div>
  );

  return (
    <div className={`md:h-dvh md:overflow-hidden min-h-dvh flex flex-col bg-background text-foreground ${mode === "desktop" ? "desktop-shell select-none" : ""}`}>
      <div className="flex-1 flex flex-col md:flex-row min-h-0 md:overflow-hidden">
        {/* Slim Left Sidebar (220px) */}
        <aside
          className={`md:w-[220px] shrink-0 md:overflow-y-auto bg-card  border-b md:border-b-0 md:border-r border-border  flex flex-col justify-between px-3 py-2 gap-2 md:p-4 md:gap-4 ${
            mac ? "md:pt-9 relative" : "md:pt-0"
          }`}
        >
          {mac && (
            <div
              data-tauri-drag-region
              className="hidden md:block absolute top-0 left-0 right-0 h-9"
            />
          )}
          <div className={`flex flex-col gap-1.5 ${mac ? "md:gap-6" : "md:gap-3"}`}>
            {/* Brand Logo */}
            <div
              data-tauri-drag-region={mode === "desktop" ? true : undefined}
              className={`flex items-center justify-between gap-2 px-2 md:px-1 ${mac ? "pt-0.5" : "md:h-14"}`}
            >
              <div className="flex items-center gap-2 min-w-0">
                <XDeskLogo className="w-7 h-7 shrink-0" />
                <span className="truncate text-[18px] font-semibold tracking-tight text-card-foreground">
                  XDesk
                </span>
              </div>
              <div className="flex items-center gap-1.5 shrink-0">
                <span
                  className="md:hidden inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-muted border border-border font-mono text-[11px] text-muted-foreground tabular-nums"
                  data-tip={health ? [tr("serverOnline"), serverInfo].filter(Boolean).join(" · ") : tr("serverOffline")}
                >
                  <span className={`w-1.5 h-1.5 rounded-full ${health ? "bg-online" : "bg-muted-foreground"}`} />
                  {health?.version ? `v${health.version}` : "—"}
                </span>
                {mode === "web" && (
                  <span className="text-[11px] px-2 py-0.5 rounded-full bg-muted border border-border text-muted-foreground font-medium">
                    {tr("webClient")}
                  </span>
                )}
              </div>
            </div>

            {/* Navigation */}
            <nav aria-label={tr("mainNavigation")} className="flex gap-1 md:flex-col">
              {visibleNav.map((item) => {
                const active = item.id === activeTab;
                return (
                  <React.Fragment key={item.id}>
                  {item.id === "stream-input" && <span aria-hidden className="my-1 hidden md:block w-px self-stretch bg-border md:mx-1 md:h-px md:w-auto" />}
                  <button
                    type="button"
                    onClick={() => onTabChange(item.id)}
                    aria-current={active ? "page" : undefined}
                    aria-label={item.label}
                    className={`flex min-w-0 flex-1 flex-col items-center gap-0.5 py-1 max-md:min-h-10 rounded-md text-[11px] md:flex-none md:flex-row md:gap-2.5 md:px-2.5 md:py-2 md:text-[13px] whitespace-nowrap active:scale-[0.98] transition-colors duration-150 ${
                      active
                        ? "font-semibold bg-muted  text-card-foreground "
                        : "font-medium text-muted-foreground  hover:bg-muted  hover:text-card-foreground "
                    }`}
                  >
                    {item.icon}
                    <span className="hidden md:inline">{item.label}</span>
                    <span className="max-w-full truncate md:hidden">{item.shortLabel}</span>
                    {item.id === "devices" && (
                      <span
                        className="ml-auto hidden md:inline text-[11px] font-normal tabular-nums text-muted-foreground"
                        data-tip={tr("deviceAvailability", onlineCount, devices.length)}
                      >
                        {onlineCount}/{devices.length}
                      </span>
                    )}
                  </button>
                  </React.Fragment>
                );
              })}
            </nav>
          </div>

          {/* Bottom Compact Status Card */}
          <div className="hidden md:flex rounded-lg bg-muted border border-border p-2.5 flex-col gap-1.5">
            <div className="flex flex-col gap-1">
              <div className="flex flex-wrap items-center justify-between gap-x-1.5 gap-y-0.5">
                <span className="inline-flex shrink-0 items-center gap-1.5 text-[12px] font-medium text-secondary-foreground">
                  <span className={`w-2 h-2 rounded-full ${health ? "bg-online" : "bg-muted-foreground"}`} />
                  {health ? tr("serverOnline") : tr("serverOffline")}
                </span>
                {serverInfo && (
                  <span className="truncate text-[11px] tabular-nums text-muted-foreground" data-tip={serverInfo} data-tip-truncate>
                    {serverInfo}
                  </span>
                )}
              </div>
              <div className="grid text-[11px] leading-snug">
                <button
                  type="button"
                  data-tip={!copyHint && serverUrl !== serverHost ? serverUrl : undefined}
                  aria-label={tr("copyServerAddress", serverUrl)}
                  onClick={copyServerUrl}
                  className="col-start-1 row-start-1 min-w-0 text-left hover:text-foreground hover:underline"
                >
                  <span
                    className={`font-mono break-all line-clamp-2 select-text ${copyHint ? "invisible" : ""}`}
                    data-tip={!copyHint && serverUrl === serverHost ? serverUrl : undefined} data-tip-truncate="lines"
                  >
                    {serverHost}
                  </span>
                </button>
                {copyHint && (
                  <InlineFeedback tone={copyHint === "copied" ? "success" : "error"}
                    className="pointer-events-none col-start-1 row-start-1 self-center">
                    {tr(copyHint)}
                  </InlineFeedback>
                )}
              </div>
            </div>
            {mode === "desktop" ? (
              <>
                <button
                  type="button"
                  onClick={() => onTabChange("local-host")}
                  className="flex items-center gap-1.5 pt-1.5 border-t border-border text-[12px] font-medium text-secondary-foreground hover:text-card-foreground"
                >
                  <span className={`w-2 h-2 rounded-full shrink-0 ${hostState === "online" ? "bg-online" : "bg-muted-foreground"}`} />
                  {tr("hostPrefix")} {hostState === "unknown" ? "—" : tr(hostState)}
                  <ChevronRight className="ml-auto w-3.5 h-3.5" aria-hidden="true" />
                </button>
                <div className="flex flex-wrap items-center justify-between gap-1.5 pt-1.5 border-t border-border">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <button
                      type="button"
                      onClick={openAbout}
                      aria-label={`${tr("aboutXDesk")} · v${APP_VERSION}`}
                      data-tip={tr("aboutXDesk")}
                      className={versionLinkClass}
                    >
                      v{APP_VERSION}
                    </button>
                    {channel === "preview" && (
                      <button
                        type="button"
                        data-tip={tr("updateChannel")}
                        onClick={() => onTabChange("account")}
                        className="rounded-full border border-border px-1.5 text-[10px] text-muted-foreground hover:text-card-foreground"
                      >
                        {tr("previewChannel")}
                      </button>
                    )}
                  </div>
                  {updating ? (
                    <button type="button" onClick={() => setShowUpdate(true)} className="inline-flex items-center gap-1 text-[11px] text-emerald-text font-medium font-mono tabular-nums">
                      <RefreshCw className="w-3 h-3 animate-spin" />
                      {updateProgress?.stage === "verifying"
                        ? tr("verifying")
                        : updateProgress?.stage === "installing"
                          ? tr("installing")
                          : updateProgress && updateProgress.pct >= 0
                            ? tr("downloadPercent", updateProgress.pct)
                            : updateProgress && updateProgress.downloaded > 0
                              ? `${(updateProgress.downloaded / 1048576).toFixed(1)}MB`
                              : tr("downloadBusy")}
                    </button>
                  ) : checkingUpdate && !backgroundUpdateCheck.current ? (
                    <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground">
                      <RefreshCw className="w-3 h-3 animate-spin" />
                      {tr("checking")}
                    </span>
                  ) : updateStatus === "updateFailed" ? (
                    <button
                      type="button"
                      onClick={() => setShowUpdate(true)}
                      data-tip={updateErrorDetail || undefined}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-error-surface border border-error-border text-error-text text-[11px] font-medium"
                    >
                      <RefreshCw className="w-3 h-3" />
                      {tr("updateFailedRetry")}
                    </button>
                  ) : updateInfo?.hasUpdate ? (
                    <button
                      type="button"
                      onClick={() => setShowUpdate(true)}
                      data-tip={updateErrorDetail || tr("silentUpdateHint", updateInfo.latestVersion)}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-emerald-surface border border-emerald-border text-emerald-text text-[11px] font-medium hover:opacity-90"
                    >
                      <Download className="w-3 h-3" />
                      {updateInfo.isRebuild ? tr("newBuildUpdate") : tr("updateVersion", updateInfo.latestVersion)}
                    </button>
                  ) : updateInfo?.isBuilding ? (
                    <button
                      type="button"
                      onClick={() => void runUpdateCheck(true)}
                      data-tip={updateErrorDetail || tr("installerBuildingHint", updateInfo.latestVersion)}
                      className={updateCheckClass}
                    >
                      <RefreshCw className="w-3 h-3" />
                      {updateHint || tr("buildingVersion", updateInfo.latestVersion)}
                    </button>
                  ) : (
                    <button
                      type="button"
                      onClick={() => void runUpdateCheck(true)}
                      data-tip={updateErrorDetail || undefined}
                      className={updateCheckClass}
                    >
                      <RefreshCw className="w-3 h-3" />
                      {updateHint || tr("checkForUpdates")}
                    </button>
                  )}
                </div>
                {updating && (
                  <UpdateDownload progress={updateProgress} />
                )}
              </>
            ) : (
              <div className="flex flex-wrap items-center justify-between gap-1.5 pt-1.5 border-t border-border">
                <button
                  type="button"
                  onClick={openAbout}
                  aria-label={`Web v${APP_VERSION} · ${tr("aboutXDesk")}`}
                  className={`${versionLinkClass} truncate`}
                  data-tip={
                    versionMismatch && health?.version
                      ? tr("cachedVersionMismatch", health.version, APP_VERSION)
                      : tr("aboutXDesk")
                  }
                >
                  Web v{APP_VERSION}
                </button>
                {checkingUpdate ? (
                  <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground shrink-0">
                    <RefreshCw className="w-3 h-3 animate-spin" />
                    {tr("checking")}
                  </span>
                ) : updateInfo?.hasUpdate ? (
                  <button
                    type="button"
                    onClick={() => void openExternalUrl(updateInfo.releaseUrl)}
                    data-tip={tr("viewReleaseHint", updateInfo.latestVersion)}
                    className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-emerald-surface border border-emerald-border text-emerald-text text-[11px] font-medium hover:opacity-90 shrink-0"
                  >
                    v{updateInfo.latestVersion} {tr("view")}
                  </button>
                ) : (
                  <button
                    type="button"
                    onClick={() => void runUpdateCheck(true)}
                    disabled={!health?.version}
                    data-tip={health?.version ? updateErrorDetail || tr("checkForServerUpdates") : undefined}
                    className={updateCheckClass}
                  >
                    <RefreshCw className="w-3 h-3" />
                    {health?.version ? updateHint || tr("checkForUpdates") : tr("noServerVersion")}
                  </button>
                )}
              </div>
            )}
            {updateFailed && !showUpdate && <span role="alert" className="sr-only">{updateErrorDetail || updateHint}</span>}
          </div>
        </aside>

        {/* Main Workspace */}
        <div className="flex-1 flex flex-col min-w-0 min-h-0 md:overflow-hidden">
          <header
            data-tauri-drag-region={mode === "desktop" ? true : undefined}
            className="relative z-20 min-h-12 md:min-h-14 py-1 bg-card border-b border-border px-3 sm:px-6 flex flex-wrap items-center justify-between gap-2 shrink-0"
          >
            <h1
              data-tauri-drag-region={mode === "desktop" ? true : undefined}
              data-tip={currentTitle} data-tip-truncate="lines"
              className="min-w-0 flex-[1_1_8rem] line-clamp-2 [overflow-wrap:anywhere] text-[15px] sm:text-[18px] leading-tight font-semibold text-card-foreground tracking-tight"
            >
              {currentTitle}
            </h1>

            <div className="ml-auto flex max-w-full flex-wrap items-center justify-end gap-1 md:gap-1.5">
              {mode === "desktop" && <ActiveForwards devices={devices} status={forwards} />}
              <Button variant="ghost" size="sm" className="relative size-8 px-0 aria-[current=page]:bg-muted aria-[current=page]:text-foreground" aria-label={tr("usageGuide")} data-tip={tr("usageGuide")}
                aria-current={activeTab === "guide" ? "page" : undefined} onClick={() => onTabChange("guide")}>
                <CircleHelp className="size-4" aria-hidden />
                {guideNeedsAttention && <span className="absolute right-1 top-1 size-1.5 rounded-full bg-warning" aria-label={tr("guideNeedsAttention")} />}
              </Button>
              <button
                type="button"
                aria-label={tr("commandOrJump")}
                aria-haspopup="dialog"
                aria-expanded={cmdOpen}
                aria-keyshortcuts={isApplePlatform() ? "Meta+K" : "Control+K"}
                data-tip={tr("commandOrJump")} data-tip-kbd={searchShortcut}
                onClick={() => setCmdOpen(true)}
                className="flex min-w-0 items-center justify-center lg:justify-between gap-2 w-8 lg:w-56 lg:px-3 h-8 rounded-md bg-card border border-border text-muted-foreground hover:border-border-strong transition-colors"
              >
                <span className="flex min-w-0 items-center gap-1.5 text-[13px]">
                  <Search className="w-4 h-4 shrink-0" />
                  <span className="hidden truncate lg:block">{tr("commandOrJump")}</span>
                </span>
                <kbd className="hidden shrink-0 lg:inline-block px-1.5 py-0.5 rounded-sm bg-muted border border-border font-mono text-[11px] text-secondary-foreground">
                  {searchShortcut}
                </kbd>
              </button>

              <LanguageSelect />
              <ThemeControl value={theme} onChange={onThemeChange} />
              {mode === "desktop" && <WindowControls />}
            </div>
          </header>

          <div className="flex-1 md:overflow-y-auto">
            <main className="p-3 sm:p-5 lg:p-6 max-w-[1200px] w-full mx-auto">
              {refreshNotice}
              <UpdateChannelContext.Provider value={mode === "desktop"
                ? { channel, disabled: checkingUpdate || updating || !policies?.local || policies.local.update_channel_locked, select: selectUpdateChannel }
                : null}>
                <ForwardRulesContext.Provider value={forwards.rules}>{children}</ForwardRulesContext.Provider>
              </UpdateChannelContext.Provider>
            </main>
          </div>
        </div>
      </div>

      <UpdateModal update={update} />
      <CommandPalette
        open={cmdOpen}
        onClose={() => setCmdOpen(false)}
        devices={devices}
        mode={mode}
        localDeviceId={localDeviceId}
        onOpenTool={onOpenTool} onConnectDevice={onConnectDevice}
      />
    </div>
  );
}
