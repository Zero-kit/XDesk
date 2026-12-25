import { useLocalizedText } from "../i18n/useLocalizedText";
import { LanguageSelect } from "../i18n/LanguageSelect";
import { tr } from "../i18n/index.ts";
import React, { useContext, useEffect, useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import {
  CircleHelp,
  ChevronRight,
  ClipboardList,
  Download,
  ExternalLink,
  Monitor,
  Moon,
  RefreshCw,
  Search,
  Server,
  ShieldCheck,
  SlidersHorizontal,
  Sun,
  Contrast,
} from "lucide-react";
import { CommandPalette } from "./CommandPalette";
import { Button, ProgressBar, WindowControls } from "./ui";
import { ABOUT_HEADING_ID } from "./account/AboutSection";
import { UpdatePolicyContext } from "../hooks/useUpdatePolicies";
import { UpdateChannelContext } from "./account/UpdateChannelSettings";
import { XDeskLogo } from "./XDeskLogo";
import { Device, HealthInfo, isDeviceOnline } from "../lib/api";
import { primaryShortcut, ClientMode, getServerBaseUrl, invokeTauri, isMacDesktop } from "../lib/platform";
import { ThemeMode } from "../lib/theme";
import {
  checkForUpdates,
  compareSemver,
  getUpdateChannel,
  setUpdateChannel,
  installSilentUpdate,
  openExternalUrl,
  subscribeUpdateProgress,
  UpdateChannel,
  UpdateCheckResult,
  UpdateProgress,
} from "../lib/updater";
import { ActiveForwards } from "./ActiveForwards";
import { APP_VERSION } from "../lib/product";

export type NavTab = "devices" | "stream-input" | "local-host" | "audit" | "guide" | "account";

const versionLinkClass = "rounded-sm font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text tabular-nums hover:text-light-on-surface hover:underline dark:hover:text-dark-on-surface";
const desktopUpdateInterval = 60 * 60 * 1000;
const shownImportantUpdates = new Set<string>();

function rememberImportantUpdate(version: string) {
  shownImportantUpdates.add(version);
  try { localStorage.setItem(`xdesk_dismissedImportantVersion:${version}`, "1"); } catch { /* Use the in-memory record. */ }
}

function hasSeenImportantUpdate(version: string) {
  if (shownImportantUpdates.has(version)) return true;
  try { return localStorage.getItem(`xdesk_dismissedImportantVersion:${version}`) === "1"; }
  catch { return false; }
}

interface AppShellProps {
  mode: ClientMode;
  activeTab: NavTab;
  onTabChange: (tab: NavTab) => void;
  theme: ThemeMode;
  onThemeChange: (t: ThemeMode) => void;
  devices: Device[];
  localDeviceId?: string;
  onOpenTool: (device:Device,tool:"files"|"terminal")=>void;
  onConnectDevice: (device: Device) => void;
  health: HealthInfo | null;
  hostRunning: boolean | null;
  guideNeedsAttention?: boolean;
  children: React.ReactNode;
}

export function AppShell({
  mode,
  activeTab,
  onTabChange,
  theme,
  onThemeChange,
  devices,
  localDeviceId = "",
  onOpenTool,
  onConnectDevice,
  health,
  hostRunning,
  guideNeedsAttention,
  children,
}: AppShellProps) {
  const [cmdOpen, setCmdOpen] = useState(false);
  const [showAbout, setShowAbout] = useState(false);
  const [updateInfo, setUpdateInfo] = useState<UpdateCheckResult | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [showUpdate, setShowUpdate] = useState(false);
  const policies = useContext(UpdatePolicyContext);
  const channel = policies?.channel ?? getUpdateChannel();
  const channelRef = useRef(channel);
  channelRef.current = channel;
  const [updateProgress, setUpdateProgress] = useState<UpdateProgress | null>(null);
  const downloadProgress = updateProgress?.stage === "downloading" && updateProgress.total > 0 ? updateProgress : null;
  const downloadPercent = downloadProgress ? Math.round(Math.min(100, Math.max(0, downloadProgress.downloaded / downloadProgress.total * 100))) : 0;
  const [updateStatus, setUpdateHint] = useState<"" | "upToDate" | "checkFailed" | "installerNotReady" | "updateFailed" | "guidePackageManagerOpened">("");
  const updateHint = updateStatus && tr(updateStatus);
  const updateFailed = updateStatus === "updateFailed" || updateStatus === "checkFailed" || updateStatus === "installerNotReady";
  const [updateErrorDetail, setUpdateErrorDetail] = useLocalizedText();

  useEffect(() => {
    if (!showAbout || activeTab !== "account") return;
    window.dispatchEvent(new Event("xdesk-show-account-about"));
    requestAnimationFrame(() => {
      const heading = document.getElementById(ABOUT_HEADING_ID);
      heading?.focus({ preventScroll: true });
      heading?.scrollIntoView({ block: "start" });
    });
    setShowAbout(false);
  }, [activeTab, showAbout]);

  function openAbout() {
    setShowAbout(true);
    onTabChange("account");
  }

  useEffect(() => {
    if (mode === "web") {
      setUpdateInfo(null);
      setUpdateHint("");
      setUpdateErrorDetail("");
    }
  }, [mode, health?.version]);

  const pendingChannelCheck = useRef(false);
  const lastChannel = useRef(channel);
  const installing = useRef(false);
  const checking = useRef(false);
  const lastUpdateCheck = useRef(0);
  const backgroundUpdateCheck = useRef(false);
  const serverVersion = useRef(health?.version);
  serverVersion.current = health?.version;

  const runUpdateCheck = async (manual: boolean, background = false) => {
    if (checking.current || installing.current || updating || (mode === "web" && !health?.version)) return;
    checking.current = true;
    backgroundUpdateCheck.current = background;
    lastUpdateCheck.current = Date.now();
    const requestedChannel = channelRef.current;
    const requestIsCurrent = () => mode === "web"
      ? serverVersion.current === health?.version
      : channelRef.current === requestedChannel;
    setCheckingUpdate(true);
    if (!background) setUpdateErrorDetail("");
    if (manual) setUpdateHint("");
    try {
      const res = await checkForUpdates(mode === "web" ? health?.version : undefined, requestedChannel);
      if (!requestIsCurrent()) return;
      setUpdateInfo(res);
      if (manual && mode === "desktop" && res.hasUpdate) setShowUpdate(true);
      if (manual && !res.hasUpdate && !res.isBuilding) {
        setUpdateHint("upToDate");
        window.setTimeout(() => setUpdateHint(""), 3000);
      }
    } catch (err) {
      if (!requestIsCurrent() || background) return;
      const detail = err instanceof Error ? err.message : String(err || "");
      setUpdateErrorDetail(detail && detail !== tr("checkFailed") ? detail : () => tr("checkFailed"));
      if (manual) {
        setUpdateHint("checkFailed");
        window.setTimeout(() => setUpdateHint(""), 3000);
      }
    } finally {
      checking.current = false;
      backgroundUpdateCheck.current = false;
      setCheckingUpdate(false);
    }
  };

  const selectUpdateChannel = (next: UpdateChannel) => {
    if (next === channel || checkingUpdate || updating) return;
    policies?.select(next);
  };

  useEffect(() => {
    if (mode !== "desktop") return;
    const changed = channel !== lastChannel.current;
    lastChannel.current = channel;
    setUpdateChannel(channel);
    if (changed) {
      setUpdateInfo(null);
      pendingChannelCheck.current = true;
    }
  }, [mode, channel]);

  useEffect(() => {
    if (!pendingChannelCheck.current || checkingUpdate || updating) return;
    pendingChannelCheck.current = false;
    void runUpdateCheck(true);
  }, [channel, checkingUpdate, updating]);

  const handleSilentUpdate = async () => {
    if (installing.current) return;
    const requestedChannel = channelRef.current;
    installing.current = true;
    let installerStarted = false;
    setUpdating(true);
    setUpdateProgress({ stage: "downloading", downloaded: 0, total: 0, pct: 0 });
    setUpdateHint("");
    setUpdateErrorDetail("");
    const unlisten = await subscribeUpdateProgress((p) => setUpdateProgress(p));
    try {
      const fresh = await checkForUpdates(undefined, requestedChannel);
      if (channelRef.current !== requestedChannel) return;
      setUpdateInfo(fresh);
      if (!fresh.hasUpdate || !fresh.downloadUrl) {
        setUpdateHint("installerNotReady");
        setUpdateErrorDetail(() =>
          fresh.isBuilding
            ? tr("desktopBuildPending", fresh.latestVersion)
            : tr("noUpdatePackageAvailable"),
        );
        window.setTimeout(() => setUpdateHint(""), 3000);
        return;
      }
      installerStarted = await installSilentUpdate(fresh.downloadUrl, requestedChannel);
      if (installerStarted && fresh.manualInstall) {
        installerStarted = false;
        setUpdateHint("guidePackageManagerOpened");
      } else if (!installerStarted) {
        setUpdateHint("updateFailed");
        setUpdateErrorDetail(() => tr("installationDidNotSucceed"));
        window.setTimeout(() => setUpdateHint(""), 3000);
      }
    } catch (err) {
      if (channelRef.current !== requestedChannel) return;
      const detail = err instanceof Error ? err.message : String(err || "");
      setUpdateHint("updateFailed");
      setUpdateErrorDetail(detail === tr("checkFailed") ? () => tr("checkFailed") : detail || (() => tr("updateFailed")));
      window.setTimeout(() => setUpdateHint(""), 3000);
    } finally {
      unlisten();
      if (!installerStarted) {
        installing.current = false;
        setUpdating(false);
        setUpdateProgress(null);
      }
    }
  };

  useEffect(() => {
    if (mode === "desktop") {
      void runUpdateCheck(false);
      const onRemoteUpdate = () => {
        void handleSilentUpdate();
      };
      window.addEventListener("xdesk:remote-update", onRemoteUpdate);
      return () => window.removeEventListener("xdesk:remote-update", onRemoteUpdate);
    }
  }, [mode]);

  useEffect(() => {
    if (mode !== "desktop" || checkingUpdate || updating) return;
    const due = () => Date.now() - lastUpdateCheck.current >= desktopUpdateInterval;
    const checkWhenDue = () => {
      if (due()) void runUpdateCheck(false, true);
    };
    let timer: number;
    const schedule = () => {
      timer = window.setTimeout(() => {
        if (due()) checkWhenDue();
        else schedule();
      }, Math.max(0, lastUpdateCheck.current + desktopUpdateInterval - Date.now()));
    };
    schedule();
    const onVisible = () => {
      if (!document.hidden) checkWhenDue();
    };
    window.addEventListener("focus", checkWhenDue);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.clearTimeout(timer);
      window.removeEventListener("focus", checkWhenDue);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [mode, channel, checkingUpdate, updating]);

  useEffect(() => {
    if (mode !== "desktop" || !updateInfo?.hasUpdate || !updateInfo.important) return;
    const version = updateInfo.latestVersion;
    if (showUpdate) {
      rememberImportantUpdate(version);
      return;
    }
    if (checkingUpdate || updating || cmdOpen || hasSeenImportantUpdate(version)) return;
    let disposed = false;
    let querying = false;
    const windowIsIdle = () => !document.hidden && document.hasFocus() &&
      !document.querySelector('[role="dialog"][data-state="open"]');
    const promptWhenIdle = async () => {
      if (disposed || querying || hasSeenImportantUpdate(version) || !windowIsIdle()) return;
      querying = true;
      const canPrompt = await invokeTauri<boolean>("can_prompt_important_update");
      querying = false;
      if (!canPrompt || disposed || !windowIsIdle() || hasSeenImportantUpdate(version)) return;
      rememberImportantUpdate(version);
      setShowUpdate(true);
    };
    void promptWhenIdle();
    const timer = window.setInterval(promptWhenIdle, 30_000);
    window.addEventListener("focus", promptWhenIdle);
    document.addEventListener("visibilitychange", promptWhenIdle);
    return () => {
      disposed = true;
      window.clearInterval(timer);
      window.removeEventListener("focus", promptWhenIdle);
      document.removeEventListener("visibilitychange", promptWhenIdle);
    };
  }, [mode, updateInfo, showUpdate, checkingUpdate, updating, cmdOpen]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setCmdOpen((prev) => !prev);
      } else if (e.key === "Escape") {
        setCmdOpen(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  const navItems: { id: NavTab; label: string; icon: React.ReactNode; desktopOnly?: boolean }[] = [
    { id: "devices", label: tr("myDevices"), icon: <Monitor className="w-[18px] h-[18px]" /> },
    { id: "audit", label: tr("auditLog"), icon: <ClipboardList className="w-[18px] h-[18px]" /> },
    { id: "stream-input", label: tr("streamingInput"), icon: <SlidersHorizontal className="w-[18px] h-[18px]" /> },
    { id: "local-host", label: tr("hostSettings"), icon: <Server className="w-[18px] h-[18px]" />, desktopOnly: true },
    { id: "account", label: tr("accountSecurity"), icon: <ShieldCheck className="w-[18px] h-[18px]" /> },
  ];

  const visibleNav = navItems.filter((n) => (mode === "desktop" ? true : !n.desktopOnly));
  const currentTitle = activeTab === "guide" ? tr("usageGuide") : visibleNav.find((n) => n.id === activeTab)?.label || tr("myDevices");
  const versionMismatch = Boolean(health?.version && health.version !== APP_VERSION);
  const searchShortcut = primaryShortcut("K");
  const mac = isMacDesktop(mode);
  const onlineCount = devices.filter(isDeviceOnline).length;
  const serverUrl = getServerBaseUrl();
  const serverInfo = [
    health?.version && `v${health.version}`,
    health?.rttMs != null && `${health.rttMs}ms`,
  ].filter(Boolean).join(" · ");
  const serverHost = (() => {
    try {
      return new URL(serverUrl).host;
    } catch {
      return serverUrl;
    }
  })();

  const [copyHint, setCopyHint] = useState("");
  const copyTimer = useRef<number>();
  useEffect(() => () => window.clearTimeout(copyTimer.current), []);

  const copyServerUrl = async () => {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(serverUrl);
      } else {
        // Self-hosted HTTP pages may not expose the Clipboard API.
        const previous = document.activeElement;
        const input = document.createElement("textarea");
        input.value = serverUrl;
        input.className = "fixed top-0 left-0 opacity-0 pointer-events-none";
        input.readOnly = true;
        document.body.appendChild(input);
        try {
          input.select();
          if (!document.execCommand("copy")) throw new Error("copy failed");
        } finally {
          input.remove();
          if (previous instanceof HTMLElement) previous.focus({ preventScroll: true });
        }
      }
      setCopyHint(tr("copied"));
    } catch {
      setCopyHint(tr("copyPermissionError"));
    }
    window.clearTimeout(copyTimer.current);
    copyTimer.current = window.setTimeout(() => setCopyHint(""), 2000);
  };

  return (
    <div className="md:h-screen md:overflow-hidden min-h-screen flex flex-col bg-light-background dark:bg-dark-background text-light-on-background dark:text-dark-on-background">
      <div className="flex-1 flex flex-col md:flex-row min-h-0 md:overflow-hidden">
        {/* Slim Left Sidebar (220px) */}
        <aside
          className={`md:w-[220px] shrink-0 md:overflow-y-auto bg-light-surface dark:bg-dark-surface border-b md:border-b-0 md:border-r border-light-border dark:border-dark-border flex flex-col justify-between p-4 gap-4 ${
            mac ? "md:pt-9 relative" : "md:pt-0"
          }`}
        >
          {mac && (
            <div
              data-tauri-drag-region
              className="hidden md:block absolute top-0 left-0 right-0 h-9"
            />
          )}
          <div className={`flex flex-col gap-6 ${mac ? "" : "md:gap-3"}`}>
            {/* Brand Logo */}
            <div
              data-tauri-drag-region={mode === "desktop" ? true : undefined}
              className={`flex items-center justify-between gap-2 px-2 md:px-1 ${mac ? "pt-0.5" : "md:h-14"}`}
            >
              <div className="flex items-center gap-2 min-w-0">
                <XDeskLogo className="w-7 h-7 shrink-0" />
                <span className="truncate text-[18px] font-semibold tracking-tight text-light-on-surface dark:text-dark-on-surface">
                  XDesk
                </span>
              </div>
              <div className="flex items-center gap-1.5 shrink-0">
                <span
                  className="md:hidden inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text tabular-nums"
                  data-tip={health ? [tr("serverOnline"), serverInfo].filter(Boolean).join(" · ") : tr("serverOffline")}
                >
                  <span className={`w-1.5 h-1.5 rounded-full ${health ? "bg-online" : "bg-light-muted-text"}`} />
                  {health?.version ? `v${health.version}` : "—"}
                </span>
                {mode === "web" && (
                  <span className="text-[11px] px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text font-medium">
                    {tr("webClient")}
                  </span>
                )}
              </div>
            </div>

            {/* Navigation */}
            <nav aria-label={tr("mainNavigation")} className="flex md:flex-col gap-1 overflow-x-auto max-md:[scrollbar-width:none] max-md:[&::-webkit-scrollbar]:hidden">
              {visibleNav.map((item) => {
                const active = item.id === activeTab;
                return (
                  <React.Fragment key={item.id}>
                  {item.id === "stream-input" && <span aria-hidden className="my-1 w-px self-stretch bg-light-border md:mx-1 md:h-px md:w-auto dark:bg-dark-border" />}
                  <button
                    type="button"
                    onClick={() => onTabChange(item.id)}
                    aria-current={active ? "page" : undefined}
                    className={`flex items-center gap-2.5 px-2.5 py-2 rounded-md text-[13px] whitespace-nowrap shrink-0 active:scale-[0.98] transition-all duration-150 ${
                      active
                        ? "font-semibold bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                        : "font-medium text-light-muted-text dark:text-dark-muted-text hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle hover:text-light-on-surface dark:hover:text-dark-on-surface"
                    }`}
                  >
                    {item.icon}
                    <span>{item.label}</span>
                    {item.id === "devices" && (
                      <span
                        className="ml-auto text-[11px] font-normal tabular-nums text-light-muted-text dark:text-dark-muted-text"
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
          <div className="hidden md:flex rounded-lg bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border p-2.5 flex-col gap-1.5">
            <div className="flex flex-col gap-1">
              <div className="flex items-center justify-between gap-1">
                <span className="inline-flex shrink-0 items-center gap-1.5 text-[12px] font-medium text-light-on-surface-subtle dark:text-dark-on-surface-subtle">
                  <span className={`w-2 h-2 rounded-full ${health ? "bg-online" : "bg-light-muted-text"}`} />
                  {health ? tr("serverOnline") : tr("serverOffline")}
                </span>
                {serverInfo && (
                  <span className="truncate text-[11px] tabular-nums text-light-muted-text dark:text-dark-muted-text" data-tip={serverInfo} data-tip-truncate>
                    {serverInfo}
                  </span>
                )}
              </div>
              <button
                type="button"
                data-tip={!copyHint && serverUrl !== serverHost ? serverUrl : undefined}
                aria-label={tr("copyServerAddress", serverUrl)}
                onClick={copyServerUrl}
                className="relative w-full text-left text-[11px] leading-snug text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface hover:underline"
              >
                <span
                  className={`font-mono break-all line-clamp-2 ${copyHint ? "invisible" : ""}`}
                  data-tip={!copyHint && serverUrl === serverHost ? serverUrl : undefined} data-tip-truncate="lines"
                >
                  {serverHost}
                </span>
                <span role="status" className="absolute inset-0 flex items-center">{copyHint}</span>
              </button>
            </div>
            {mode === "desktop" ? (
              <>
                <button
                  type="button"
                  onClick={() => onTabChange("local-host")}
                  className="flex items-center gap-1.5 pt-1.5 border-t border-light-border dark:border-dark-border text-[12px] font-medium text-light-on-surface-subtle dark:text-dark-on-surface-subtle hover:text-light-on-surface dark:hover:text-dark-on-surface"
                >
                  <span className={`w-2 h-2 rounded-full shrink-0 ${hostRunning ? "bg-online" : "bg-light-muted-text"}`} />
                  {tr("hostPrefix")} {hostRunning == null ? "—" : hostRunning ? tr("running") : tr("stopped")}
                  <ChevronRight className="ml-auto w-3.5 h-3.5" aria-hidden="true" />
                </button>
                <div className="flex flex-wrap items-center justify-between gap-1.5 pt-1.5 border-t border-light-border dark:border-dark-border">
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
                        className="rounded-full border border-light-border px-1.5 text-[10px] text-light-muted-text hover:text-light-on-surface dark:border-dark-border dark:text-dark-muted-text dark:hover:text-dark-on-surface"
                      >
                        {tr("previewChannel")}
                      </button>
                    )}
                  </div>
                  {updating ? (
                    <button type="button" onClick={() => setShowUpdate(true)} className="inline-flex items-center gap-1 text-[11px] text-emerald-text dark:text-online font-medium font-mono tabular-nums">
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
                    <span className="inline-flex items-center gap-1 text-[11px] text-light-muted-text dark:text-dark-muted-text">
                      <RefreshCw className="w-3 h-3 animate-spin" />
                      {tr("checking")}
                    </span>
                  ) : updateStatus === "updateFailed" ? (
                    <button
                      type="button"
                      onClick={() => setShowUpdate(true)}
                      data-tip={updateErrorDetail || undefined}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-error-surface border border-error-border text-error-text dark:bg-hud-danger-bg dark:border-hud-danger/30 dark:text-hud-danger text-[11px] font-medium"
                    >
                      <RefreshCw className="w-3 h-3" />
                      {tr("updateFailedRetry")}
                    </button>
                  ) : updateInfo?.hasUpdate ? (
                    <button
                      type="button"
                      onClick={() => setShowUpdate(true)}
                      data-tip={updateErrorDetail || tr("silentUpdateHint", updateInfo.latestVersion)}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online text-[11px] font-medium hover:opacity-90"
                    >
                      <Download className="w-3 h-3" />
                      {updateInfo.isRebuild ? tr("newBuildUpdate") : tr("updateVersion", updateInfo.latestVersion)}
                    </button>
                  ) : updateInfo?.isBuilding ? (
                    <button
                      type="button"
                      onClick={() => void runUpdateCheck(true)}
                      data-tip={updateErrorDetail || tr("installerBuildingHint", updateInfo.latestVersion)}
                      className="inline-flex items-center gap-1 text-[11px] text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface transition-colors"
                    >
                      <RefreshCw className="w-3 h-3" />
                      {updateHint || tr("buildingVersion", updateInfo.latestVersion)}
                    </button>
                  ) : (
                    <button
                      type="button"
                      onClick={() => void runUpdateCheck(true)}
                      data-tip={updateErrorDetail || undefined}
                      className="inline-flex items-center gap-1 text-[11px] text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface transition-colors"
                    >
                      <RefreshCw className="w-3 h-3" />
                      {updateHint || tr("checkForUpdates")}
                    </button>
                  )}
                </div>
                {updating && (
                  <div className="flex flex-col gap-1 pt-0.5">
                    <div className="w-full h-1.5 rounded-full bg-light-border dark:bg-dark-border overflow-hidden">
                      <div
                        className="h-full rounded-full bg-online transition-all duration-150"
                        style={{
                          width:
                            updateProgress?.stage === "verifying" || updateProgress?.stage === "installing"
                              ? "100%"
                              : updateProgress && updateProgress.pct >= 0
                                ? `${Math.max(4, updateProgress.pct)}%`
                                : "35%",
                        }}
                      />
                    </div>
                    {updateProgress && updateProgress.downloaded > 0 && (
                      <span className="font-mono text-[10px] text-light-muted-text dark:text-dark-muted-text tabular-nums text-right">
                        {(updateProgress.downloaded / 1048576).toFixed(1)}
                        {updateProgress.total > 0 ? ` / ${(updateProgress.total / 1048576).toFixed(1)} MB` : " MB"}
                      </span>
                    )}
                  </div>
                )}
              </>
            ) : (
              <div className="flex flex-wrap items-center justify-between gap-1.5 pt-1.5 border-t border-light-border dark:border-dark-border">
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
                  <span className="inline-flex items-center gap-1 text-[11px] text-light-muted-text dark:text-dark-muted-text shrink-0">
                    <RefreshCw className="w-3 h-3 animate-spin" />
                    {tr("checking")}
                  </span>
                ) : updateInfo?.hasUpdate ? (
                  <button
                    type="button"
                    onClick={() => void openExternalUrl(updateInfo.releaseUrl)}
                    data-tip={tr("viewReleaseHint", updateInfo.latestVersion)}
                    className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online text-[11px] font-medium hover:opacity-90 shrink-0"
                  >
                    v{updateInfo.latestVersion} {tr("view")}
                  </button>
                ) : (
                  <button
                    type="button"
                    onClick={() => void runUpdateCheck(true)}
                    disabled={!health?.version}
                    data-tip={health?.version ? updateErrorDetail || tr("checkForServerUpdates") : undefined}
                    className="inline-flex items-center gap-1 text-[11px] text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface transition-colors shrink-0"
                  >
                    <RefreshCw className="w-3 h-3" />
                    {health?.version ? updateHint || tr("checkForUpdates") : tr("noServerVersion")}
                  </button>
                )}
              </div>
            )}
          </div>
        </aside>

        {/* Main Workspace */}
        <div className="flex-1 flex flex-col min-w-0 min-h-0 md:overflow-hidden">
          <header
            data-tauri-drag-region={mode === "desktop" ? true : undefined}
            className="relative z-20 min-h-14 py-1 bg-light-surface dark:bg-dark-surface border-b border-light-border dark:border-dark-border px-3 sm:px-6 flex items-center justify-between gap-2 shrink-0"
          >
            <h1
              data-tauri-drag-region={mode === "desktop" ? true : undefined}
              className="min-w-0 text-[15px] sm:text-[18px] leading-tight font-semibold text-light-on-surface dark:text-dark-on-surface tracking-tight"
            >
              {currentTitle}
            </h1>

            <div className="flex shrink-0 items-center gap-1.5">
              {mode === "desktop" && <ActiveForwards devices={devices} />}
              <Button variant="ghost" size="sm" className="relative" aria-label={tr("usageGuide")} data-tip={tr("usageGuide")}
                aria-current={activeTab === "guide" ? "page" : undefined} onClick={() => onTabChange("guide")}>
                <CircleHelp className="size-4" aria-hidden />
                {guideNeedsAttention && <span className="absolute right-1 top-1 size-1.5 rounded-full bg-warning" aria-label={tr("guideNeedsAttention")} />}
              </Button>
              <button
                type="button"
                aria-label={tr("commandOrJump")}
                data-tip={tr("commandOrJump")} data-tip-kbd={searchShortcut}
                onClick={() => setCmdOpen(true)}
                className="flex min-w-0 items-center justify-center lg:justify-between gap-2 w-8 lg:w-56 lg:px-3 h-8 rounded-md bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text hover:border-light-border-strong dark:hover:border-dark-border-strong transition-colors"
              >
                <span className="flex min-w-0 items-center gap-1.5 text-[13px]">
                  <Search className="w-4 h-4 shrink-0" />
                  <span className="hidden truncate lg:block">{tr("commandOrJump")}</span>
                </span>
                <kbd className="hidden shrink-0 lg:inline-block px-1.5 py-0.5 rounded-sm bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border font-mono text-[11px] text-light-on-surface-subtle dark:text-dark-on-surface-subtle">
                  {searchShortcut}
                </kbd>
              </button>

              <LanguageSelect />
              <div
                role="group"
                aria-label={tr("theme")}
                className="inline-flex items-center p-0.5 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border"
              >
                {(
                  [
                    { id: "light", label: tr("light"), icon: <Sun className="w-4 h-4" /> },
                    { id: "dark", label: tr("dark"), icon: <Moon className="w-4 h-4" /> },
                    { id: "system", label: tr("system"), icon: <Contrast className="w-4 h-4" /> },
                  ] as const
                ).map((t) => {
                  const active = theme === t.id;
                  return (
                    <button
                      key={t.id}
                      type="button"
                      aria-label={t.label} data-tip={t.label}
                      aria-pressed={active}
                      onClick={() => onThemeChange(t.id)}
                      className={`w-7 h-7 rounded-sm flex items-center justify-center transition-colors ${
                        active
                          ? "bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface shadow-sm"
                          : "text-light-on-surface-subtle dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface"
                      }`}
                    >
                      {t.icon}
                    </button>
                  );
                })}
              </div>
              {mode === "desktop" && <WindowControls />}
            </div>
          </header>

          <div className="flex-1 md:overflow-y-auto">
            <main className="p-3 sm:p-5 lg:p-6 max-w-[1200px] w-full mx-auto">
              {mode === "web" && health?.version && compareSemver(health.version.replace(/^v/, ""), APP_VERSION) > 0 && (
                <div className="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-light-border bg-light-surface px-3 py-2 text-sm shadow-sm dark:border-dark-border dark:bg-dark-surface">
                  <span>{tr("guideServerUpdated", health.version.replace(/^v/, ""))}</span>
                  <Button variant="primary" onClick={() => window.location.reload()}>{tr("refresh")}</Button>
                </div>
              )}
              <UpdateChannelContext.Provider value={mode === "desktop"
                ? { channel, disabled: checkingUpdate || updating || !policies?.local || policies.local.update_channel_locked, select: selectUpdateChannel }
                : null}>
                {children}
              </UpdateChannelContext.Provider>
            </main>
          </div>
        </div>
      </div>

      {updateInfo && <Dialog.Root open={showUpdate} onOpenChange={setShowUpdate}>
        <Dialog.Portal>
          <Dialog.Overlay className="fixed inset-0 z-50 animate-backdrop-enter bg-black/45 backdrop-blur-sm" />
          <Dialog.Content className="fixed inset-x-4 top-1/2 z-50 mx-auto max-h-[calc(100dvh-2rem)] max-w-md animate-modal-enter overflow-y-auto rounded-xl border border-light-border bg-light-surface p-5 text-light-on-surface shadow-lg [translate:0_-50%] dark:border-dark-border dark:bg-dark-surface dark:text-dark-on-surface">
            <Dialog.Title className="section-title">{tr("guideDesktopUpdate")}</Dialog.Title>
            {updateInfo.important && <div className="mt-2 space-y-1">
              <span className="inline-flex rounded-full bg-warning/15 px-2 py-0.5 text-xs font-medium text-warning-text dark:text-warning">
                {tr("importantUpdate")}
              </span>
              <p className="text-xs text-light-muted-text dark:text-dark-muted-text">{updateInfo.importantReason || tr("importantUpdateHelp")}</p>
            </div>}
            <Dialog.Description className="mt-3 flex flex-wrap items-center gap-2 rounded-md bg-light-surface-subtle px-3 py-2 text-xs dark:bg-dark-surface-subtle">
              <span className="break-all font-mono tabular-nums">v{updateInfo.currentVersion} → v{updateInfo.latestVersion}</span>
              <span className="rounded-full border border-light-border bg-light-surface px-2 py-0.5 dark:border-dark-border dark:bg-dark-surface">
                {tr(channel === "preview" ? "previewChannel" : "stableChannel")}
              </span>
              {!!updateInfo.size && <span className="ml-auto whitespace-nowrap font-mono text-light-muted-text dark:text-dark-muted-text">
                {(updateInfo.size / 1048576).toFixed(1)} MB
              </span>}
            </Dialog.Description>
            {updateInfo.notes && <p className="mt-3 max-h-32 overflow-y-auto whitespace-pre-wrap break-words rounded-md border border-light-border bg-light-surface-subtle/60 p-3 text-xs leading-relaxed dark:border-dark-border dark:bg-dark-surface-subtle/60">{updateInfo.notes}</p>}
            <a href={updateInfo.releaseUrl} target="_blank" rel="noopener noreferrer" onClick={event => {
              event.preventDefault();
              void openExternalUrl(updateInfo.releaseUrl);
            }} className="mt-2 inline-flex items-center gap-1 text-xs text-light-muted-text underline-offset-4 hover:text-light-on-surface hover:underline dark:text-dark-muted-text dark:hover:text-dark-on-surface">
              {tr("guideReleaseNotes")} <ExternalLink size={12} aria-hidden="true" />
            </a>
            {updating && <div className="mt-3 space-y-1.5">
              <div className="flex flex-wrap items-center justify-between gap-x-2 text-xs">
                <span role="status" className="font-medium">
                  {tr(updateProgress?.stage === "verifying" ? "verifying" : updateProgress?.stage === "installing"
                    ? updateInfo.manualInstall ? "guidePackageManager" : "installing" : "downloadBusy")}
                </span>
                {downloadProgress && <span className="ml-auto font-mono tabular-nums text-light-muted-text dark:text-dark-muted-text">
                  {(downloadProgress.downloaded / 1048576).toFixed(1)} / {(downloadProgress.total / 1048576).toFixed(1)} MB · {downloadPercent}%
                </span>}
              </div>
              {downloadProgress && <ProgressBar label={tr("downloadBusy")} value={downloadPercent} />}
            </div>}
            {!updating && updateHint && <p role="status" className={`mt-2 break-words text-xs ${
              updateFailed ? "text-error-text dark:text-hud-danger" : "text-light-muted-text dark:text-dark-muted-text"
            }`}>{updateErrorDetail || updateHint}</p>}
            <div className="mt-4 flex flex-wrap justify-end gap-2">
              <Button variant="secondary" onClick={() => setShowUpdate(false)}>{tr(updating ? "guideUpdateBackground" : updateInfo.important ? "guideLater" : "cancel")}</Button>
              {!updating && <Button variant="primary" disabled={!updateInfo.hasUpdate} onClick={() => void handleSilentUpdate()}>
                {tr(updateInfo.manualInstall ? "guideDownloadOpenPackage" : "guideUpdateNow")}
              </Button>}
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>}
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
