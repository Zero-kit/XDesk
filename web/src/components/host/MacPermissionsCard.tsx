import { tr } from "../../i18n/index.ts";
import { useState } from "react";
import { ExternalLink, KeyRound, RefreshCw, ShieldAlert, ShieldCheck } from "lucide-react";
import { Button, Card, SettingRow } from "../ui";
import { invokeTauri, invokeTauriStrict } from "../../lib/platform";

export interface MacPermissions {
  supported: boolean;
  screen_recording: boolean;
  accessibility: boolean;
}

export interface MacLocalSignStatus {
  supported: boolean;
  has_cert: boolean;
  app_signed: boolean;
  can_sign_app: boolean;
  virtual_gamepad: boolean;
  app_path: string;
}

interface MacPermissionsCardProps {
  perms: MacPermissions;
  signStatus: MacLocalSignStatus | null;
  onRefresh: () => void;
  onRequestPerm: (kind: "screen" | "accessibility" | "both") => void;
  onSignStatusChange: (next: MacLocalSignStatus) => void;
}

export function MacPermissionsCard({
  perms,
  signStatus,
  onRefresh,
  onRequestPerm,
  onSignStatusChange,
}: MacPermissionsCardProps) {
  const [signing, setSigning] = useState(false);
  const [signMsg, setSignMsg] = useState("");
  const [signDone, setSignDone] = useState(false);

  const openSettings = async (kind: "screen" | "accessibility") => {
    await invokeTauri("open_macos_privacy_settings", { kind });
  };

  const handleSetupLocalSign = async () => {
    if (signing) return;
    setSigning(true);
    setSignDone(false);
    setSignMsg(tr("signingProgress"));
    try {
      const next = await invokeTauriStrict<MacLocalSignStatus>("setup_macos_local_sign");
      onSignStatusChange(next);
      setSignDone(true);
      setSignMsg(tr("signingComplete"));
    } catch (err) {
      setSignMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setSigning(false);
    }
  };

  const allPermsReady = perms.screen_recording && perms.accessibility;

  return (
    <Card className="flex flex-col gap-4">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="section-title">{tr("macosPermissions")}</h2>
            <span
              className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-medium border ${
                allPermsReady
                  ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                  : "bg-warning-surface border-warning-border text-warning-text dark:bg-warning/15 dark:border-warning/30 dark:text-warning"
              }`}
            >
              {allPermsReady ? (
                <ShieldCheck className="w-3 h-3" />
              ) : (
                <ShieldAlert className="w-3 h-3" />
              )}
              {allPermsReady ? tr("allPermissionsGranted") : tr("hostPermissionsRequired")}
            </span>
          </div>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text mt-0.5">
            {tr("hostPermissionsHelp")}
          </p>
        </div>
        <Button variant="secondary" size="sm" onClick={onRefresh}>
          <RefreshCw className="w-3.5 h-3.5" />
          {tr("refreshStatus")}
        </Button>
      </header>

      <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
        <SettingRow
          wideControl
          title={tr("screenRecording")}
          description={tr("screenRecordingHelp")}
          control={
            <div className="flex flex-wrap items-center gap-2">
              <span
                className={`px-2 py-0.5 rounded text-[11px] font-medium ${
                  perms.screen_recording
                    ? "bg-emerald-surface text-emerald-text border border-emerald-border dark:bg-online/15 dark:border-online/30 dark:text-online"
                    : "bg-error-surface text-error-text border border-error-border dark:bg-hud-danger-bg dark:text-hud-danger dark:border-hud-danger/30"
                }`}
              >
                {perms.screen_recording ? tr("granted") : tr("denied")}
              </span>
              {!perms.screen_recording && (
                <Button variant="primary" size="sm" onClick={() => onRequestPerm("screen")}>
                  {tr("requestAccess")}
                </Button>
              )}
              <Button variant="secondary" size="sm" onClick={() => void openSettings("screen")}>
                <ExternalLink className="w-3 h-3" />
                {tr("systemSettings")}
              </Button>
            </div>
          }
        />
        <SettingRow
          wideControl
          title={tr("accessibility")}
          description={tr("accessibilityHelp")}
          control={
            <div className="flex flex-wrap items-center gap-2">
              <span
                className={`px-2 py-0.5 rounded text-[11px] font-medium ${
                  perms.accessibility
                    ? "bg-emerald-surface text-emerald-text border border-emerald-border dark:bg-online/15 dark:border-online/30 dark:text-online"
                    : "bg-error-surface text-error-text border border-error-border dark:bg-hud-danger-bg dark:text-hud-danger dark:border-hud-danger/30"
                }`}
              >
                {perms.accessibility ? tr("granted") : tr("denied")}
              </span>
              {!perms.accessibility && (
                <Button variant="primary" size="sm" onClick={() => onRequestPerm("accessibility")}>
                  {tr("requestAccess")}
                </Button>
              )}
              <Button variant="secondary" size="sm" onClick={() => void openSettings("accessibility")}>
                <ExternalLink className="w-3 h-3" />
                {tr("systemSettings")}
              </Button>
            </div>
          }
        />
        {signStatus?.supported && (signStatus.can_sign_app || !signStatus.app_path) && (
          <SettingRow
            wideControl
            title={tr("localSigning")}
            description={
              signStatus.app_signed
                ? tr("localSigningReady")
                : !signStatus.can_sign_app
                  ? tr("localSigningDev")
                  : tr("localSigningHelp")
            }
            control={
              <div className="flex flex-wrap items-center gap-2">
                <span
                  className={`px-2 py-0.5 rounded text-[11px] font-medium ${
                    signStatus.app_signed
                      ? "bg-emerald-surface text-emerald-text border border-emerald-border dark:bg-online/15 dark:border-online/30 dark:text-online"
                      : "bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text border border-light-border dark:border-dark-border"
                  }`}
                >
                  {signStatus.app_signed ? tr("configured") : tr("notConfigured")}
                </span>
                {!signStatus.app_signed && signStatus.can_sign_app && (
                  <Button variant="primary" size="sm" disabled={signing} onClick={() => void handleSetupLocalSign()}>
                    <KeyRound className="w-3 h-3" />
                    {signing ? tr("signing") : signStatus.has_cert ? tr("signAgain") : tr("setUpSigning")}
                  </Button>
                )}
              </div>
            }
          />
        )}
      </div>
      {signMsg && (
        <div className="flex flex-wrap items-center justify-between gap-2 animate-panel-enter">
          <p role={!signing && !signDone ? "alert" : "status"} className={`text-[12px] [overflow-wrap:anywhere] ${signDone ? "text-emerald-text dark:text-online" : signing ? "text-light-muted-text dark:text-dark-muted-text" : "text-error-text dark:text-hud-danger"}`}>
            {signMsg}
          </p>
          {signDone && (
            <Button variant="primary" size="sm" className="shrink-0" onClick={() => void invokeTauri("restart_app")}>
              {tr("restartXdeskNow")}
            </Button>
          )}
        </div>
      )}
    </Card>
  );
}
