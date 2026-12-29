import { useContext, useEffect, useRef, useState } from "react";
import { useLocalizedText } from "../i18n/useLocalizedText";
import { tr } from "../i18n/index.ts";
import { invokeTauri, type ClientMode } from "../lib/platform";
import { checkForUpdates, getUpdateChannel, setUpdateChannel, installSilentUpdate, subscribeUpdateProgress,
  type UpdateChannel, type UpdateCheckResult, type UpdateProgress } from "../lib/updater";
import { UpdatePolicyContext } from "./useUpdatePolicies";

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

export function useAppUpdater(mode: ClientMode, version: string | undefined, cmdOpen: boolean) {
  const [updateInfo, setUpdateInfo] = useState<UpdateCheckResult | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [showUpdate, setShowUpdate] = useState(false);
  const policies = useContext(UpdatePolicyContext);
  const channel = policies?.channel ?? getUpdateChannel();
  const channelRef = useRef(channel);
  channelRef.current = channel;
  const [updateProgress, setUpdateProgress] = useState<UpdateProgress | null>(null);
  const [updateStatus, setUpdateStatus] = useState<"" | "upToDate" | "noNewStableServer" | "checkFailed" | "installerNotReady" | "updateFailed" | "guidePackageManagerOpened">("");
  const mounted = useRef(false);
  const hintTimer = useRef<number>();
  const stopProgress = useRef<() => void>();
  const detachProgress = () => {
    const stop = stopProgress.current;
    stopProgress.current = undefined;
    try { stop?.(); } catch { /* Best-effort listener removal. */ }
  };
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      window.clearTimeout(hintTimer.current);
      detachProgress();
    };
  }, []);
  const setUpdateHint = (status: typeof updateStatus, temporary = false) => {
    window.clearTimeout(hintTimer.current);
    if (!mounted.current) return;
    setUpdateStatus(status);
    hintTimer.current = temporary ? window.setTimeout(() => setUpdateStatus(""), 3000) : undefined;
  };
  const updateHint = updateStatus && tr(updateStatus);
  const updateFailed = updateStatus === "updateFailed" || updateStatus === "checkFailed" || updateStatus === "installerNotReady";
  const updateCheckClass = `inline-flex items-center gap-1 text-[11px] transition-colors ${
    updateFailed ? "text-error-text dark:text-hud-danger" : "text-muted-foreground hover:text-foreground"
  }`;
  const [updateErrorDetail, setUpdateErrorDetail] = useLocalizedText();

  useEffect(() => {
    if (mode === "web") {
      setUpdateInfo(null);
      setUpdateHint("");
      setUpdateErrorDetail("");
    }
  }, [mode, version]);

  const pendingChannelCheck = useRef(false);
  const lastChannel = useRef(channel);
  const installing = useRef(false);
  const checking = useRef(false);
  const lastUpdateCheck = useRef(0);
  const backgroundUpdateCheck = useRef(false);
  const serverVersion = useRef(version);
  serverVersion.current = version;

  const runUpdateCheck = async (manual: boolean, background = false) => {
    if (checking.current || installing.current || updating || (mode === "web" && !version)) return;
    checking.current = true;
    backgroundUpdateCheck.current = background;
    lastUpdateCheck.current = Date.now();
    const requestedChannel = channelRef.current;
    const requestIsCurrent = () => mode === "web"
      ? serverVersion.current === version
      : channelRef.current === requestedChannel;
    setCheckingUpdate(true);
    if (!background) setUpdateErrorDetail("");
    if (manual) setUpdateHint("");
    try {
      const res = await checkForUpdates(mode === "web" ? version : undefined, requestedChannel);
      if (!mounted.current || !requestIsCurrent()) return;
      setUpdateInfo(res);
      if (manual && mode === "desktop" && res.hasUpdate) setShowUpdate(true);
      if (manual && !res.hasUpdate && !res.isBuilding) {
        setUpdateHint(mode === "web" ? "noNewStableServer" : "upToDate", true);
      }
    } catch (err) {
      if (!mounted.current || !requestIsCurrent() || background) return;
      const detail = err instanceof Error ? err.message : String(err || "");
      setUpdateErrorDetail(detail && detail !== tr("checkFailed") ? detail : () => tr("checkFailed"));
      if (manual) {
        setUpdateHint("checkFailed", true);
      }
    } finally {
      checking.current = false;
      backgroundUpdateCheck.current = false;
      if (mounted.current) setCheckingUpdate(false);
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
    try {
      stopProgress.current = await subscribeUpdateProgress(p => {
        if (mounted.current) setUpdateProgress(p);
      });
      if (!mounted.current) return;
      const fresh = await checkForUpdates(undefined, requestedChannel);
      if (!mounted.current || channelRef.current !== requestedChannel) return;
      setUpdateInfo(fresh);
      if (!fresh.hasUpdate || !fresh.downloadUrl) {
        setUpdateHint("installerNotReady", true);
        setUpdateErrorDetail(() =>
          fresh.isBuilding
            ? tr("desktopBuildPending", fresh.latestVersion)
            : tr("noUpdatePackageAvailable"),
        );
        return;
      }
      installerStarted = await installSilentUpdate(fresh.downloadUrl, requestedChannel);
      if (!mounted.current) return;
      if (installerStarted && fresh.manualInstall) {
        installerStarted = false;
        setUpdateHint("guidePackageManagerOpened");
      } else if (!installerStarted) {
        setUpdateHint("updateFailed", true);
        setUpdateErrorDetail(() => tr("installationDidNotSucceed"));
      }
    } catch (err) {
      if (!mounted.current || channelRef.current !== requestedChannel) return;
      const detail = err instanceof Error ? err.message : String(err || "");
      setUpdateHint("updateFailed", true);
      setUpdateErrorDetail(detail === tr("checkFailed") ? () => tr("checkFailed") : detail || (() => tr("updateFailed")));
    } finally {
      detachProgress();
      if (!installerStarted) {
        installing.current = false;
        if (mounted.current) {
          setUpdating(false);
          setUpdateProgress(null);
        }
      }
    }
  };

  useEffect(() => {
    if (mode === "desktop") {
      void runUpdateCheck(false);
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

  return { updateInfo, checkingUpdate, updating, showUpdate, setShowUpdate, policies, channel, updateProgress, updateStatus, backgroundUpdateCheck, updateHint, updateFailed, updateCheckClass, updateErrorDetail, runUpdateCheck, selectUpdateChannel, handleSilentUpdate };
}
