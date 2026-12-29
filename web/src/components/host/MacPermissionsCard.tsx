import { tr } from "../../i18n/index.ts";
import { useState } from "react";
import { ExternalLink, RefreshCw, ShieldAlert, ShieldCheck } from "lucide-react";
import { Button, Card, ConfirmDialog, InlineFeedback, SettingRow } from "../ui";
import { invokeTauri, invokeTauriStrict } from "../../lib/platform";
import { useSubmitLock } from "../../hooks/useSubmitLock";

export interface MacPermissions {
  supported: boolean;
  screen_recording: boolean;
  accessibility: boolean;
}

interface MacPermissionsCardProps {
  perms: MacPermissions;
  onRefresh: () => void;
  onRequestPerm: (kind: "screen" | "accessibility" | "both") => void;
}

export function MacPermissionsCard({
  perms,
  onRefresh,
  onRequestPerm,
}: MacPermissionsCardProps) {
  const restarting = useSubmitLock();
  const [confirmRestart, setConfirmRestart] = useState(false);
  const [restartFailed, setRestartFailed] = useState(false);

  const openSettings = async (kind: "screen" | "accessibility") => {
    await invokeTauri("open_macos_privacy_settings", { kind });
  };

  const restart = () => restarting.run(async signal => {
    setConfirmRestart(false);
    setRestartFailed(false);
    try {
      await invokeTauriStrict("restart_app");
    } catch {
      if (!signal.aborted) setRestartFailed(true);
    }
  });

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
                  ? "bg-emerald-surface border-emerald-border text-emerald-text"
                  : "bg-warning-surface border-warning-border text-warning-text"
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
          <p className="text-[13px] text-muted-foreground mt-0.5">
            {tr("hostPermissionsHelp")}
          </p>
        </div>
        <Button variant="secondary" size="sm" onClick={onRefresh}>
          <RefreshCw className="w-3.5 h-3.5" />
          {tr("refreshStatus")}
        </Button>
      </header>

      <div className="divide-y divide-border border-t border-border">
        <SettingRow
          wideControl
          title={tr("screenRecording")}
          description={tr("screenRecordingHelp")}
          control={
            <div className="flex flex-wrap items-center gap-2">
              <span
                className={`px-2 py-0.5 rounded text-[11px] font-medium ${
                  perms.screen_recording
                    ? "bg-emerald-surface text-emerald-text border border-emerald-border"
                    : "bg-error-surface text-error-text border border-error-border"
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
                    ? "bg-emerald-surface text-emerald-text border border-emerald-border"
                    : "bg-error-surface text-error-text border border-error-border"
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
      </div>
      <div>
        <Button variant="secondary" size="sm" disabled={restarting.pending} onClick={() => setConfirmRestart(true)}>
          {tr("restartXdeskNow")}
        </Button>
      </div>
      {restartFailed && <InlineFeedback tone="error">{tr("restartXdeskFailed")}</InlineFeedback>}
      <ConfirmDialog open={confirmRestart} title={tr("restartXdeskNow")}
        description={tr("restartXdeskInterruptsSessions")} confirmLabel={tr("restartXdeskNow")}
        onCancel={() => setConfirmRestart(false)} onConfirm={() => void restart()} />
    </Card>
  );
}
