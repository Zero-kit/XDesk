import { AutoStartRow } from "../components/host/AutoStartRow";
import { WindowsDriverRow } from "../components/host/WindowsDriverRow";
import { DiagnosticsCard } from "../components/host/DiagnosticsCard";
import { LauncherSettings } from "../components/host/LauncherSettings";
import { SettingsPanel, SettingsRoot, SettingsTabs } from "../components/SettingsTabs";
import { PortForwardSettings } from "../components/host/PortForwardSettings";
import { tr } from "../i18n/index.ts";
import { useCallback, useEffect, useState, type Dispatch, type SetStateAction } from "react";
import { MacLocalSignStatus, MacPermissions, MacPermissionsCard } from "../components/host/MacPermissionsCard";
import { ConfirmDialog, Button, Card, InlineFeedback, SegmentedControl, SettingRow, Switch } from "../components/ui";
import { localPlatform, invokeTauri, invokeTauriStrict } from "../lib/platform";
import { DEFAULT_HOST_CONFIG, LocalHostConfig } from "../lib/prefs";
import type { WinServiceStatus, HostStatus } from "../lib/hostStatus";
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
            <p className="text-[13px] text-muted-foreground">
              {tr("hostSecurityHelp")}
            </p>
          </div>
          <span
            role="status"
            className={`shrink-0 inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full border text-[12px] font-medium ${
              hostState === "online"
                ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                : "bg-muted  border-border  text-muted-foreground "
            }`}
          >
            <span
              className={`w-2 h-2 rounded-full ${
                hostState === "online" ? "bg-online" : "bg-muted-foreground "
              }`}
            />
            {tr(hostLabels[hostState])}
          </span>
        </header>

        <div className="divide-y divide-border border-t border-border">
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
            className="disabled:opacity-60 divide-y divide-border"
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
                        : "bg-muted  text-muted-foreground  border border-border "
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
          <p className="text-[13px] text-muted-foreground">
            {tr(perms?.supported || windowsHost ? "displayPrivacyHelp" : "screenPrivacyHelp")}
          </p>
        </header>

        <div className="divide-y divide-border border-t border-border">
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
            <p className="text-[13px] text-muted-foreground">{tr("encoderPriorityHelp")}</p>
          </header>

          <div className="divide-y divide-border border-t border-border">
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
        <div className="sticky bottom-4 z-20 shadow-md flex flex-wrap items-center gap-2 rounded-md border border-warning-border bg-warning-surface dark:border-warning/30 bg-card px-3 py-2">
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
