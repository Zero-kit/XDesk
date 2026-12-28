import { SettingsPanel, SettingsRoot, SettingsTabs } from "../components/SettingsTabs";
import { PortForwardSettings } from "../components/host/PortForwardSettings";
import { tr } from "../i18n/index.ts";
import { useCallback, useEffect, useMemo, useState, type Dispatch, type SetStateAction } from "react";
import { ArrowDown, ArrowUp, ClipboardCopy, FolderOpen } from "lucide-react";
import { MacLocalSignStatus, MacPermissions, MacPermissionsCard } from "../components/host/MacPermissionsCard";
import { ConfirmDialog, Button, Card, Checkbox, InlineFeedback, Input, Select, SegmentedControl, SettingRow, Switch } from "../components/ui";
import { getDesktopInfo, getServerBaseUrl, localPlatform, invokeTauri, invokeTauriStrict, isTauriRuntime } from "../lib/platform";
import { DEFAULT_HOST_CONFIG, LocalHostConfig } from "../lib/prefs";
import type { WinServiceStatus, HostStatus } from "../lib/hostStatus";
import { APP_VERSION } from "../lib/product";

type Feedback = { text: string; tone: "info" | "success" | "error" };

interface LocalHostPageProps {
  hostState: HostStatus;
  winSvc: WinServiceStatus | null;
  setWinSvc: (next: WinServiceStatus) => void;
  onInstallService: (config?: LocalHostConfig) => Promise<WinServiceStatus>;
  serviceSyncFailed: boolean;
  config: LocalHostConfig;
  onChange: (next: LocalHostConfig) => Promise<boolean> | void;
  onForwardApplied: (next: LocalHostConfig) => void;
  draft: Partial<LocalHostConfig>;
  setDraft: Dispatch<SetStateAction<Partial<LocalHostConfig>>>;
  svcBusy: boolean;
  setSvcBusy: Dispatch<SetStateAction<boolean>>;
}

interface LinuxOutputs {
  kind: "gnome" | "kde" | "wlroots" | "x11" | "wayland";
  outputs: string[];
  probed: boolean;
}

const hostLabels = {
  online: "hostRunning", offline: "hostOffline", unknown: "hostStatusUnknown", stopped: "hostStopped", paused: "incomingConnectionsPaused",
} as const;

type DriverStatus = "ready" | "other" | "missing";
type DriverState = DriverStatus | "checking" | "unknown";
type DriverError = "driverFailed" | "driverRemoveFailed" | "driverInUse" | "driverUnmanaged";
type DriverResult = { driver: DriverState; removable: boolean; error?: DriverError };
type DriverAction = "install" | "remove";

// Keep only the in-flight operation across page changes. Windows owns the installed state.
let driverOperation: { action: DriverAction; result: Promise<DriverResult> } | undefined;

async function queryDriver(): Promise<DriverResult> {
  const [driver, removable] = await Promise.all([
    invokeTauri<DriverStatus>("virtual_driver_status"),
    invokeTauri<boolean>("can_remove_virtual_driver"),
  ]);
  return { driver: driver ?? "unknown", removable: Boolean(removable) };
}

async function changeDriver(action: DriverAction): Promise<DriverResult> {
  let error: DriverError | undefined;
  try {
    await invokeTauriStrict(action === "install" ? "install_virtual_driver" : "remove_virtual_driver");
  } catch (err) {
    error = action === "install" ? "driverFailed"
      : err === "driver_in_use" ? "driverInUse"
      : err === "driver_unmanaged" ? "driverUnmanaged" : "driverRemoveFailed";
  }
  const status = await queryDriver();
  if (action === "install" && status.driver !== "ready") error = "driverFailed";
  return { ...status, error };
}

function AutoStartRow({ enabled, onChange }: { enabled: boolean; onChange: (next: boolean) => void }) {
  const [failed, setFailed] = useState(false);
  const [checking, setChecking] = useState(false);

  useEffect(() => {
    if (!isTauriRuntime()) return;
    let active = true;
    void invokeTauriStrict("sync_auto_start", { retry: false })
      .then(() => { if (active) setFailed(false); })
      .catch(() => { if (active) setFailed(true); });
    return () => { active = false; };
  }, [enabled]);

  const retry = async () => {
    setChecking(true);
    try {
      await invokeTauriStrict("sync_auto_start", { retry: true });
      setFailed(false);
    } catch {
      setFailed(true);
    } finally {
      setChecking(false);
    }
  };
  return <SettingRow
    title={tr("startInBackgroundAtLogin")}
    description={failed ? <InlineFeedback tone="error">{tr("autoStartFailed")}</InlineFeedback> : tr("loginStartupHelp")}
    control={<div className="flex items-center gap-2">
      {failed && <Button size="xs" variant="secondary" disabled={checking}
        onClick={() => void retry()}>{tr(checking ? "checking" : "retry")}</Button>}
      <Switch checked={enabled} disabled={checking} onChange={onChange} label={tr("startInBackgroundAtLogin")} />
    </div>}
  />;
}

function WindowsDriverRow({ running }: { running: boolean }) {
  const [{ driver, removable, error }, setStatus] = useState<DriverResult>({ driver: "checking", removable: false });
  const [busy, setBusy] = useState<DriverAction | undefined>(driverOperation?.action);
  const [confirmRemove, setConfirmRemove] = useState(false);
  useEffect(() => {
    let active = true;
    void (driverOperation?.result ?? queryDriver()).then(next => {
      if (active) {
        setStatus(next);
        setBusy(undefined);
      }
    });
    return () => { active = false; };
  }, []);

  const run = async (action: DriverAction) => {
    driverOperation ??= {
      action,
      result: changeDriver(action).finally(() => { driverOperation = undefined; }),
    };
    setBusy(driverOperation.action);
    setStatus(await driverOperation.result);
    setBusy(undefined);
  };
  const descriptions = {
    checking: "checking",
    ready: running ? "driverStagedRunning" : "driverStaged",
    other: "driverOther", missing: "driverPrompt",
  } as const;
  return <>
    <SettingRow title="VirtualDrivers VDD 26.12.3"
      description={error || driver === "unknown"
        ? <InlineFeedback tone="error">{tr(error ?? "driverUnknown")}</InlineFeedback>
        : tr(descriptions[driver])}
      control={<div className="flex flex-wrap justify-end gap-2">
        {driver === "unknown" && <Button disabled={!!busy} onClick={async () => {
          setStatus({ driver: "checking", removable: false });
          setStatus(await queryDriver());
        }}>{tr("retry")}</Button>}
        <Button variant="primary" disabled={!!busy || driver === "checking" || driver === "ready"} onClick={() => void run("install")}>
          {tr(driver === "checking" ? "checking" : busy === "install" ? "installing" : driver === "ready" ? "driverInstalled" : "installDriver")}
        </Button>
        {removable && driver !== "missing" && <Button variant="danger" disabled={!!busy}
          onClick={() => setConfirmRemove(true)}>
          {tr(busy === "remove" ? "working" : "removeVirtualDriver")}
        </Button>}
      </div>}
    />
    <ConfirmDialog open={confirmRemove} title={tr("removeVirtualDriver")}
      description={tr("confirmRemoveVirtualDriver")} confirmLabel={tr("removeVirtualDriver")} danger
      onCancel={() => setConfirmRemove(false)}
      onConfirm={() => { setConfirmRemove(false); void run("remove"); }}
    />
  </>;
}

function DiagnosticsCard({ config }: { config: LocalHostConfig }) {
  const [feedback, setFeedback] = useState<Feedback>();
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (feedback?.tone !== "success") return;
    const timer = window.setTimeout(() => setFeedback(undefined), 3000);
    return () => window.clearTimeout(timer);
  }, [feedback]);

  const run = async (action: "open" | "copy") => {
    if (busy) return;
    setBusy(true);
    setFeedback(undefined);
    try {
      if (action === "open") {
        const dir = await invokeTauriStrict<string>("open_log_dir");
        setFeedback(dir ? { tone: "success", text: tr("opened", dir) }
          : { tone: "error", text: tr("localFolderFailed") });
        return;
      }
      const [devInfo, recentHostLog, recentViewerLog] = await Promise.all([
        getDesktopInfo(),
        invokeTauriStrict<string>("read_recent_host_log", { maxLines: 60 }),
        invokeTauriStrict<string>("read_recent_viewer_log", { maxLines: 60 }),
      ]);
      const report = [
        `XDesk v${APP_VERSION}`,
        `Server: ${getServerBaseUrl()}`,
        `Host: ${devInfo ? `${devInfo.hostname} (${devInfo.os}/${devInfo.arch})` : navigator.userAgent}`,
        `Config: encoder=${config.encoder}, allow_remote=${config.allow_remote_control}, virtual_display=${config.virtual_display}`,
        "--- host.log (tail 60) ---",
        recentHostLog || "(empty)",
        "--- viewer.log (tail 60) ---",
        recentViewerLog || "(empty)",
      ].join("\n");
      await navigator.clipboard.writeText(report);
      setFeedback({ tone: "success", text: tr("diagnosticsCopied") });
    } catch {
      setFeedback({ tone: "error", text: tr(action === "open" ? "localFolderFailed" : "diagnosticsCopyFailed") });
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="flex flex-col gap-4">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="section-title">{tr("logsDiagnostics")}</h2>
          <p className="secondary-text">{tr("diagnosticsHelp")}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="secondary" size="sm" disabled={busy} onClick={() => void run("open")}>
            <FolderOpen className="w-3.5 h-3.5" />
            {tr("openLogsFolder")}
          </Button>
          <Button variant="primary" size="sm" disabled={busy} onClick={() => void run("copy")}>
            <ClipboardCopy className="w-3.5 h-3.5" />
            {tr("copyDiagnostics")}
          </Button>
        </div>
      </header>
      {feedback && (
        <InlineFeedback tone={feedback.tone} className="text-xs font-mono animate-panel-enter">
          {feedback.text}
        </InlineFeedback>
      )}
    </Card>
  );
}

export function LocalHostPage({
  config, onChange, onForwardApplied, hostState = "unknown", draft, setDraft, svcBusy, setSvcBusy,
  winSvc, setWinSvc, onInstallService, serviceSyncFailed,
}: LocalHostPageProps) {
  const windowsHost = localPlatform() === "windows";
  const [tab, setTab] = useState("sharing");
  const [linux, setLinux] = useState<LinuxOutputs | null>(null);
  const [perms, setPerms] = useState<MacPermissions | null>(null);
  const [signStatus, setSignStatus] = useState<MacLocalSignStatus | null>(null);
  const pending = !!winSvc?.installed && Object.keys(draft).length > 0;
  const saved = config;
  if (pending) config = { ...config, ...draft };
  const [confirmRestart, setConfirmRestart] = useState(false);
  const [svcMsg, setSvcMsg] = useState<Feedback>();

  const refreshPerms = useCallback(async () => {
    const [permRes, signRes] = await Promise.all([
      invokeTauri<MacPermissions>("get_macos_permissions"),
      invokeTauri<MacLocalSignStatus>("get_macos_local_sign_status"),
    ]);
    if (permRes) {
      setPerms(permRes);
    }
    if (signRes) {
      setSignStatus(signRes);
    }
  }, []);

  useEffect(() => {
    void refreshPerms();
    void invokeTauri<LinuxOutputs>("linux_outputs").then(setLinux);
    const onFocus = () => {
      void refreshPerms();
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [refreshPerms]);

  const requestPerm = async (kind: "screen" | "accessibility" | "both") => {
    const res = await invokeTauri<MacPermissions>("request_macos_permission", { kind });
    if (res) {
      setPerms(res);
    }
  };

  const handleToggleWinService = async (install: boolean) => {
    if (svcBusy) return;
    setSvcBusy(true);
    setSvcMsg({ text: install ? tr("installingService") : tr("removingService"), tone: "info" });
    try {
      const next = install ? await onInstallService() : await invokeTauriStrict<WinServiceStatus>("uninstall_windows_service");
      if (install && !next.running) throw new Error(tr("serviceNotReady"));
      setWinSvc(next);
      if (!next.installed) setDraft({});
      setSvcMsg({ text: install ? tr("serviceEnabled") : tr("serviceRemoved"), tone: "success" });
    } catch (err) {
      setSvcMsg({ text: err instanceof Error ? err.message : String(err), tone: "error" });
    } finally {
      setSvcBusy(false);
    }
  };

  const update = <K extends keyof LocalHostConfig>(key: K, val: LocalHostConfig[K]) => {
    if (
      winSvc?.installed &&
      ["allow_terminal", "disable_files", "launchers", "lock_on_disconnect", "privacy_screen", "virtual_display", "virtual_display_res", "virtual_display_hz"].includes(key)
    ) {
      setDraft((prev) => {
        const next = { ...prev, [key]: val };
        if (JSON.stringify(saved[key]) === JSON.stringify(val)) delete next[key];
        return next;
      });
      return;
    }
    onChange({ ...saved, [key]: val });
    if (
      key === "allow_remote_control" &&
      val === true &&
      perms?.supported &&
      (!perms.screen_recording || !perms.accessibility)
    ) {
      void requestPerm("both");
    }
  };

  const applyService = async () => {
    setConfirmRestart(false);
    if (svcBusy || !winSvc?.installed || !saved.allow_remote_control) return;
    setSvcBusy(true);
    setSvcMsg({ text: tr("applyingServiceSettings"), tone: "info" });
    try {
      const next = await onInstallService(config);
      if (!next.running) throw new Error(tr("serviceNotReady"));
      setWinSvc(next);
      if (pending && await onChange(config) === false) {
        setSvcMsg({ text: tr("saveFailed"), tone: "error" });
        return;
      }
      setDraft(current => {
        const remaining = { ...current };
        for (const key of Object.keys(draft) as (keyof LocalHostConfig)[]) {
          if (current[key] === draft[key]) delete remaining[key];
        }
        return remaining;
      });
      setSvcMsg({ text: tr("serviceRestarted"), tone: "success" });
    } catch (e) {
      setSvcMsg({ text: String(e), tone: "error" });
    } finally {
      setSvcBusy(false);
    }
  };

  return (
    <SettingsRoot value={tab} onValueChange={setTab} className="settings-page w-full">
      <SettingsTabs label={tr("hostSettings")} sections={[
        ["sharing", tr("sharingPermissions")], ["forwarding", tr("portForward")], ["launcher", tr("applicationLauncher")],
      ]} />
      <ConfirmDialog
        open={confirmRestart}
        title={tr(pending ? "applySettingsAndRestartService" : "repairService")}
        description={tr(pending && !serviceSyncFailed ? "serviceRestartWarning" : "repairServiceWarning")}
        confirmLabel={tr(pending ? "applyAndRestart" : "repairAndRestart")}
        onCancel={() => setConfirmRestart(false)}
        onConfirm={applyService}
      />
      <SettingsPanel value="sharing">
      {perms?.supported && (
        <MacPermissionsCard
          perms={perms}
          signStatus={signStatus}
          onRefresh={() => void refreshPerms()}
          onRequestPerm={(kind) => void requestPerm(kind)}
          onSignStatusChange={setSignStatus}
        />
      )}

      {/* Card 1: 被控安全与无人值守 */}
      <Card className="flex flex-col gap-4">
        <header className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="section-title">{tr("hostSecurityUnattendedAccess")}</h2>
            <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
              {tr("hostSecurityHelp")}
            </p>
          </div>
          <span
            role="status"
            className={`shrink-0 inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full border text-[12px] font-medium ${
              hostState === "online"
                ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                : "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text"
            }`}
          >
            <span
              className={`w-2 h-2 rounded-full ${
                hostState === "online" ? "bg-online" : "bg-light-muted-text dark:bg-dark-muted-text"
              }`}
            />
            {tr(hostLabels[hostState])}
          </span>
        </header>

        <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
          <SettingRow
            title={tr("allowRemoteControl")}
            description={tr("remoteControlHelp")}
            control={
              <Switch
                checked={config.allow_remote_control}
                onChange={(v) => update("allow_remote_control", v)}
                label={tr("allowRemoteControl")}
              />
            }
          />
          <SettingRow title={tr("hostSessionNotice")} description={tr("hostSessionNoticeHelp")}
            control={<Switch label={tr("hostSessionNotice")} checked={config.show_host_sessions}
              onChange={enabled => update("show_host_sessions", enabled)} />} />
          <fieldset
            disabled={svcBusy || (windowsHost && !winSvc)}
            className="disabled:opacity-60 divide-y divide-light-border dark:divide-dark-border"
          >
            <SettingRow
              title={tr("allowRemoteTerminal")}
              description={tr("terminalAccessHelp")}
              control={
                <Switch
                  checked={config.allow_terminal}
                  onChange={(v) => update("allow_terminal", v)}
                  label={tr("allowRemoteTerminal")}
                />
              }
            />
            <SettingRow
              title={tr("allowFileManagementAndTransfers")}
              description={tr("fileAccessHelp")}
              control={
                <Switch
                  checked={!config.disable_files}
                  onChange={(v) => update("disable_files", !v)}
                  label={tr("allowFileManagementAndTransfers")}
                />
              }
            />
          </fieldset>
          {perms?.supported && (
            <SettingRow
              title={tr("macGamepadMapping")}
              description={signStatus?.virtual_gamepad === false && !config.mac_gamepad_mapping
                ? tr("macGamepadMappingUnavailable")
                : tr("macGamepadMappingHelp")}
              control={<Switch
                checked={config.mac_gamepad_mapping}
                onChange={(value) => update("mac_gamepad_mapping", value)}
                label={tr("macGamepadMapping")}
              />}
            />
          )}
          <AutoStartRow enabled={config.auto_start} onChange={v => update("auto_start", v)} />
          <SettingRow
            title={tr("lockOnDisconnect")}
            description={tr("lockOnDisconnectHelp")}
            control={
              <Switch
                checked={config.lock_on_disconnect}
                onChange={(v) => update("lock_on_disconnect", v)}
                label={tr("lockOnDisconnect")}
              />
            }
          />
          {winSvc?.supported && (
            <SettingRow
              wideControl
              title={tr("windowsServiceModeUacAndLock")}
              description={tr("windowsServiceHelp")}
              control={
                <div className="flex flex-wrap items-center gap-2">
                  <span
                    className={`px-2 py-0.5 rounded text-[11px] font-medium ${
                      winSvc.running
                        ? "bg-emerald-surface text-emerald-text border border-emerald-border dark:bg-online/15 dark:border-online/30 dark:text-online"
                        : "bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text border border-light-border dark:border-dark-border"
                    }`}
                  >
                    {winSvc.running ? tr("serviceRunning") : winSvc.installed ? tr("serviceStopped") : tr("notInstalled")}
                  </span>
                  {winSvc.installed && !pending && saved.allow_remote_control && (
                    <Button size="sm" variant="secondary" disabled={svcBusy} onClick={() => setConfirmRestart(true)}>
                      {tr("repairService")}
                    </Button>
                  )}
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={svcBusy || pending || (!winSvc.installed && !saved.allow_remote_control)}
                    onClick={() => void handleToggleWinService(!winSvc.installed)}
                  >
                    {svcBusy ? tr("working") : winSvc.installed ? tr("removeService") : tr("installService")}
                  </Button>
                </div>
              }
            />
          )}
        </div>
        {winSvc?.installed && saved.allow_remote_control && !svcBusy && (serviceSyncFailed || (winSvc.running && hostState === "offline")) && (
          <InlineFeedback tone="info" className="text-xs">
            {tr(serviceSyncFailed ? "serviceSyncFailed" : "serviceOfflineHelp")}
          </InlineFeedback>
        )}
        {svcMsg && (
          <InlineFeedback tone={svcMsg.tone} className="text-xs animate-panel-enter">{svcMsg.text}</InlineFeedback>
        )}
      </Card>

      {/* Card 2: 显示与隐私 */}
      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="section-title">{tr("displayPrivacy")}</h2>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
            {tr(perms?.supported || windowsHost ? "displayPrivacyHelp" : "screenPrivacyHelp")}
          </p>
        </header>

        <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
          {linux && (
            <div className="py-4 space-y-2 text-[13px] break-words">
              <h3 className="font-medium">{tr("linuxVirtualOutputs")}</h3>
              <p className="secondary-text">{linux.outputs.length ? <span className="font-mono">{linux.outputs.join(" · ")}</span> : tr(linux.probed ? "linuxNoOutput" : "linuxUnknownOutput")}</p>
              <p className="secondary-text">{tr(({ gnome: "linuxGnome", kde: "linuxKde", wlroots: "linuxWlroots", x11: "linuxX11", wayland: "linuxWayland" } as const)[linux.kind])}</p>
              <Button size="xs" onClick={async () => setLinux(await invokeTauri<LinuxOutputs>("linux_outputs"))}>{tr("probeOutputs")}</Button>
            </div>
          )}
          {(windowsHost || perms?.supported) && (
            <>
              <SettingRow
                title={tr("autoVirtualDisplay")}
                description={tr(windowsHost ? "virtualWindowsHelp" : "virtualDisplayHelp")}
                control={
                  <Switch
                    checked={config.virtual_display}
                    onChange={(v) => update("virtual_display", v)}
                    label={tr("autoVirtualDisplay")}
                  />
                }
              />
              {windowsHost && <WindowsDriverRow running={!!winSvc?.running} />}
              {config.virtual_display && (
                <SettingRow
                  title={tr("virtualRefresh")}
                  description={tr("virtualRefreshHelp")}
                  control={<SegmentedControl<60 | 120>
                    ariaLabel={tr("virtualRefresh")}
                    value={config.virtual_display_hz ?? DEFAULT_HOST_CONFIG.virtual_display_hz}
                    onChange={(v) => update("virtual_display_hz", v)}
                    options={[{ value: 60, label: "60 Hz" }, { value: 120, label: "120 Hz" }]}
                  />}
                />
              )}
              {config.virtual_display && (
                <SettingRow
                  title={tr("defaultVirtualResolution")}
                  description={tr("virtualResolutionHelp")}
                  control={
                    <SegmentedControl
                      ariaLabel={tr("defaultVirtualResolution")}
                      value={config.virtual_display_res}
                      onChange={(v) => update("virtual_display_res", v)}
                      options={[
                        { value: "1920x1080", label: "1080p", mono: true },
                        { value: "2560x1440", label: "2K", mono: true },
                        { value: "3840x2160", label: "4K", mono: true },
                        { value: "3440x1440", label: "21:9", mono: true },
                      ]}
                    />
                  }
                />
              )}
            </>
          )}
          <SettingRow
            title={tr("enablePrivacyModeOnConnection")}
            description={tr("privacyConnectionHelp")}
            control={
              <Switch
                checked={config.privacy_screen}
                onChange={(v) => update("privacy_screen", v)}
                label={tr("enablePrivacyModeOnConnection")}
              />
            }
          />
        </div>
      </Card>

      {/* Card 3: 底层硬件（仅 Windows 展示编码器偏好，移除未实现的占位死选项） */}
      {windowsHost && (
        <Card className="flex flex-col gap-4">
          <header>
            <h2 className="section-title">{tr("hardware")}</h2>
            <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">{tr("encoderPriorityHelp")}</p>
          </header>

          <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
            <SettingRow
              wideControl
              title={tr("videoEncoder")}
              description={
                config.encoder === "native"
                  ? tr("nativeEncoderHelp")
                  : tr("autoEncoderHelp")
              }
              control={
                <SegmentedControl
                  ariaLabel={tr("videoEncoder")}
                  value={config.encoder === "videotoolbox" ? "auto" : config.encoder}
                  onChange={(v) => update("encoder", v)}
                  options={[
                    { value: "auto", label: tr("autoLabel") },
                    { value: "amf", label: "AMD AMF" },
                    { value: "nvenc", label: "NVIDIA NVENC" },
                    { value: "qsv", label: "Intel QSV" },
                    { value: "native", label: tr("nativeHardwareOnly") },
                  ]}
                />
              }
            />
          </div>
        </Card>
      )}

      <DiagnosticsCard config={config} />
      </SettingsPanel>
      <SettingsPanel value="forwarding">
        <Card><PortForwardSettings settings={saved.port_forward} onApplied={onForwardApplied} /></Card>
      </SettingsPanel>
      <SettingsPanel value="launcher">
      <Card>
        <fieldset disabled={svcBusy || (windowsHost && !winSvc)} className="min-w-0 disabled:opacity-60">
          <LauncherSettings
            pending={pending}
            windows={windowsHost}
            items={config.launchers ?? []}
            onChange={(items) => update("launchers", items)}
          />
        </fieldset>
      </Card>
      </SettingsPanel>
      {pending && (
        <div className="sticky bottom-4 z-20 shadow-md flex flex-wrap items-center gap-2 rounded-md border border-warning-border bg-warning-surface dark:border-warning/30 dark:bg-dark-surface px-3 py-2">
          <span role="status" className="mr-auto text-xs text-warning-text dark:text-warning">{tr("servicePendingWarning")}</span>
          <Button disabled={svcBusy} onClick={() => setDraft({})}>{tr("discardChanges")}</Button>
          <Button
            variant="primary"
            disabled={svcBusy || !config.allow_remote_control}
            onClick={() => setConfirmRestart(true)}
          >
            {tr("applyAndRestartService")}
          </Button>
        </div>
      )}
    </SettingsRoot>
  );
}

function LauncherSettings({
  items,
  onChange,
  windows,
  pending,
}: {
  pending: boolean;
  items: LocalHostConfig["launchers"];
  onChange: (items: LocalHostConfig["launchers"]) => void;
  windows: boolean;
}) {
  const [kind, setKind] = useState<"steam" | "app">("app");
  const [name, setName] = useState("");
  const [target, setTarget] = useState("");
  const [editing, setEditing] = useState<number | null>(null);
  const [icon, setIcon] = useState("");
  const [feedback, setFeedback] = useState<Feedback>();
  const [games, setGames] = useState<typeof items>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [scanning, setScanning] = useState(false);
  const existing = useMemo(() => new Set(items.filter(item => item.kind === "steam").map(item => item.target)), [items]);
  const chosen = useMemo(() => new Set(selected.filter(id => !existing.has(id))), [existing, selected]);
  const atLimit = items.length + chosen.size >= 32;
  const clear = () => {
    setEditing(null);
    setName("");
    setTarget("");
    setIcon("");
    setFeedback(undefined);
  };
  const pick = async () => {
    try {
      const app = await invokeTauriStrict<{ target: string; name: string; icon: string } | null>("choose_launcher");
      if (app) {
        setName(app.name.slice(0, 40));
        setTarget(app.target);
        setIcon(app.icon);
        setFeedback(undefined);
      }
    } catch (e) {
      setFeedback({ text: String(e), tone: "error" });
    }
  };
  const scan = async () => {
    setScanning(true);
    setGames([]);
    setFeedback(undefined);
    try {
      const found = await invokeTauriStrict<typeof items>("steam_games");
      setSelected([]);
      setGames(found);
      setFeedback(found.length ? undefined : { text: tr("noInstalledGamesFound"), tone: "info" });
    } catch (e) {
      setFeedback({ text: String(e), tone: "error" });
    } finally {
      setScanning(false);
    }
  };
  const move = (i: number, by: number) => {
    const copy = [...items];
    [copy[i], copy[i + by]] = [copy[i + by], copy[i]];
    onChange(copy);
  };
  const path = target.trim();
  const valid =
    kind === "steam"
      ? /^[1-9]\d{0,9}$/.test(path) && Number(path) <= 4294967295
      : windows
        ? /^[a-z]:[\\/].+\.exe$/i.test(path)
        : /^\/[^/].+/.test(path);
  const duplicate = items.some((item, i) => i !== editing && item.kind === kind && item.target === path);
  return (
    <section className="launcher-editor space-y-3 text-sm">
      <header className="flex flex-wrap items-center gap-2">
        <h2 className="section-title">{tr("appGameLauncher")}</h2>
        <span className="mr-auto secondary-text tabular-nums">{items.length} / 32</span>
        <Button size="md" disabled={editing !== null || scanning || items.length >= 32} aria-busy={scanning} onClick={scan}>
          {tr(scanning ? "working" : "scanSteam")}
        </Button>
      </header>
      <p className="secondary-text">{tr("launcherHelp")}</p>
      {items.map((item, i) => (
        <div
          key={i}
          className="flex flex-wrap items-center gap-2 border-b border-light-border dark:border-dark-border pb-3"
        >
          {item.icon && <img className="shrink-0" width={20} height={20} alt="" src={"data:image/png;base64," + item.icon} />}
          <div className="flex min-w-0 flex-[1_1_12rem] flex-col gap-0.5">
            <span className="truncate" data-tip={item.name} data-tip-truncate>
              {item.name}
            </span>
            <span className="truncate text-light-muted-text dark:text-dark-muted-text text-xs" data-tip={item.target} data-tip-truncate>
              {item.kind === "steam" && "Steam · "}
              {item.target}
            </span>
          </div>
          <div className="ml-auto flex max-w-full flex-wrap justify-end gap-1">
            <Button size="xs" disabled={!i || editing !== null} aria-label={tr("moveUp")} data-tip={tr("moveUp")} onClick={() => move(i, -1)}>
              <ArrowUp aria-hidden className="size-3.5" />
            </Button>
            <Button
              size="xs"
              disabled={i === items.length - 1 || editing !== null}
              aria-label={tr("moveDown")} data-tip={tr("moveDown")}
              onClick={() => move(i, 1)}
            >
              <ArrowDown aria-hidden className="size-3.5" />
            </Button>
            <Button
              size="xs"
              disabled={pending}
              onClick={() =>
                void invokeTauriStrict("test_launcher", { index: i })
                  .then(() => setFeedback({ text: tr("launchPrefix") + item.name, tone: "success" }))
                  .catch((e) => setFeedback({ text: String(e), tone: "error" }))
              }
            >
              {tr("test")}
            </Button>
            <Button
              size="xs"
              onClick={() => {
                setEditing(i);
                setName(item.name);
                setTarget(item.target);
                setKind(item.kind);
                setIcon(item.icon || "");
              }}
            >
              {tr("edit")}
            </Button>
            <Button size="xs" variant="danger" disabled={editing !== null} onClick={() => onChange(items.filter((_, j) => i !== j))}>
              {tr("remove")}
            </Button>
          </div>
        </div>
      ))}
      <div className="launcher-fields">
        <Select
          aria-label={tr("itemType")}
          data-tip={tr("itemType")}
          value={kind}
          onValueChange={(next) => {
            setKind(next === "steam" ? "steam" : "app");
            setTarget("");
            setIcon("");
          }}
          options={[
            { value: "app", label: tr("app") },
            { value: "steam", label: tr("steamGame") },
          ]}
        />
        <Input
          className="w-full"
          placeholder={tr("displayName")}
          aria-label={tr("displayName")}
          maxLength={40}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <Input
          className="launcher-target w-full"
          aria-label={tr("launchTarget")}
          value={target}
          onChange={(e) => {
            setTarget(e.target.value);
            setIcon("");
          }}
          placeholder={kind === "steam" ? "Steam App ID" : windows ? tr("fullPathToLocalExe") : tr("absolutePathToAppOrExecutable")}
        />
        <div className="launcher-actions flex flex-wrap items-center justify-end gap-2">
          {kind === "app" && <Button size="md" onClick={pick}>{tr("chooseApp")}</Button>}
          <Button
            size="md"
            variant="primary"
            disabled={!valid || !name.trim() || duplicate || (editing === null && items.length >= 32)}
            onClick={() => {
              const entry = { name: name.trim(), kind, target: path, icon };
              onChange(editing === null ? [...items, entry] : items.map((item, i) => (i === editing ? entry : item)));
              clear();
            }}
          >
            {editing === null ? tr("add") : tr("save")}
          </Button>
          {editing !== null && <Button size="md" onClick={clear}>{tr("cancel")}</Button>}
        </div>
      </div>
      {feedback && <InlineFeedback tone={feedback.tone} className="text-[13px]">{feedback.text}</InlineFeedback>}
      {!!games.length && (
        <div className="space-y-2">
          <div className="max-h-48 space-y-0.5 overflow-y-auto rounded-md border border-light-border dark:border-dark-border p-1">
            {games.map((g) => (
              <label key={g.target} className="flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-[13px] hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle has-[:disabled]:cursor-default has-[:disabled]:opacity-50">
                <Checkbox
                  checked={chosen.has(g.target)}
                  disabled={existing.has(g.target) || (atLimit && !chosen.has(g.target))}
                  onCheckedChange={(checked) =>
                    setSelected(checked ? [...selected, g.target] : selected.filter((id) => id !== g.target))
                  }
                />
                <span className="min-w-0 truncate" data-tip={g.name} data-tip-truncate>{g.name}</span>
              </label>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="primary"
              disabled={!chosen.size || editing !== null || chosen.size + items.length > 32}
              onClick={() => {
                onChange([
                  ...items,
                  ...games
                    .filter(g => chosen.has(g.target))
                    .map((g) => ({ ...g, name: g.name.slice(0, 40) })),
                ]);
                setGames([]);
              }}
            >
              {tr("addSelectedGames", chosen.size)}
            </Button>
            <Button variant="secondary" onClick={() => setGames([])}>{tr("close")}</Button>
          </div>
        </div>
      )}
      {path && (!valid || duplicate) && (
        <p className="text-xs text-warning-text dark:text-warning">{duplicate ? tr("alreadyAdded") : tr("checkThePathOrGameId")}</p>
      )}
    </section>
  );
}
