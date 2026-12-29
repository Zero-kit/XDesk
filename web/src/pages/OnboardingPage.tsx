import { displayVersion } from "../lib/semver";
import { useEffect, useState } from "react";
import { tr } from "../i18n/index.ts";
import type { MacAccess } from "../hooks/useHostRuntime";
import { MacAccessPrompt } from "../components/host/MacAccessPrompt";
import type { NavTab } from "../components/AppShell";
import { Button, Card, SettingRow, Switch, DisclosureRow, InlineFeedback } from "../components/ui";
import type { HealthInfo } from "../lib/api";
import { streamHintKey } from "../lib/onboarding";
import { accountSyncActive, updateAccountSync } from "../lib/accountSync.ts";
import { getServerBaseUrl, invokeTauri, invokeTauriStrict, localPlatform, streamShortcuts, type ClientMode } from "../lib/platform";

const guideDescription = "text-[13px] leading-relaxed text-muted-foreground ";
const guideRows = "mt-3 border-t border-border ";
function BrowserCheckStatus({ status }: { status: "checking" | "guideSupported" | "unavailable" | "guideNotChecked" }) {
  return <span className={`whitespace-nowrap rounded-full border px-2 py-0.5 text-[11px] font-medium ${
    status === "guideSupported"
      ? "border-emerald-border bg-emerald-surface text-emerald-text"
      : "border-border bg-muted text-muted-foreground   "
  }`}>{tr(status)}</span>;
}

interface Props {
  mode: ClientMode;
  health: HealthInfo | null;
  onRefreshHealth: () => Promise<void>;
  firstRun: boolean;
  onFinish: () => void;
  macAccess?: MacAccess;
  onNavigate: (tab: NavTab) => void;
  hostAllowed: boolean;
  onHostAllowed: (allowed: boolean) => void;
}

export function OnboardingPage({ mode, health, onRefreshHealth, firstRun, onNavigate, onFinish, macAccess, hostAllowed, onHostAllowed }: Props) {
  const serverVersion = displayVersion(health?.version);
  const [checking, setChecking] = useState(false);
  const [clipboardReadable, setClipboardReadable] = useState<boolean | null>(null);
  const [checkingClipboard, setCheckingClipboard] = useState(false);
  const [browserVideoSupported, setBrowserVideoSupported] = useState<boolean | null>(null);
  const [resetStatus, setResetStatus] = useState<boolean | null>(null);
  const [encoders, setEncoders] = useState<string[] | null>(null);
  const [checkingEncoders, setCheckingEncoders] = useState(false);
  const [encoderProbeComplete, setEncoderProbeComplete] = useState(false);
  const platform = localPlatform();
  useEffect(() => {
    if (mode !== "web") return;
    if (typeof VideoDecoder === "undefined") {
      setBrowserVideoSupported(false);
      return;
    }
    let cancelled = false;
    void VideoDecoder.isConfigSupported({ codec: "avc1.42001f", hardwareAcceleration: "prefer-hardware" })
      .then(result => { if (!cancelled) setBrowserVideoSupported(result.supported === true); })
      .catch(() => { if (!cancelled) setBrowserVideoSupported(false); });
    return () => { cancelled = true; };
  }, [mode]);
  const resetHints = async () => {
    try {
      localStorage.removeItem(streamHintKey);
      if (mode === "desktop") await invokeTauriStrict("reset_native_stream_hint");
      if (accountSyncActive()) updateAccountSync({ stream_hint_seen: false });
      setResetStatus(true);
    } catch {
      setResetStatus(false);
    }
  };
  const browserChecks = [
    [tr("guideWebCodecs"), browserVideoSupported],
    [tr("guidePointerLock"), typeof document.documentElement.requestPointerLock === "function"],
    [tr("guideKeyboardLock"), typeof (navigator as Navigator & { keyboard?: { lock?: unknown } }).keyboard?.lock === "function"],
  ] as const;

  const keys = streamShortcuts();
  const shortcutLabels = [mode === "desktop" ? keys.mouseLock : keys.toolbar, keys.metrics, keys.viewOnly, keys.mouseAuto];
  const shortcutCopy = tr(mode === "desktop" ? "guideNativeShortcuts" : "guideStreamShortcuts", "\u0001", "\u0002", "\u0003", "\u0004");

  return <div className="settings-page w-full">
    {firstRun && <Card className="flex flex-wrap items-center justify-between gap-3">
      <div><h2 className="section-title">{tr("guideWelcome")}</h2><p className={guideDescription}>{tr("guideWelcomeHelp")}</p></div>
      <div className="flex gap-2">
        <Button variant="secondary" onClick={() => onNavigate("devices")}>{tr("guideLater")}</Button>
        <Button variant="primary" onClick={onFinish}>{tr("guideOpenDevices")}</Button>
      </div>
    </Card>}
    <Card>
      <h2 className="section-title">{tr("guideConnection")}</h2>
      <div className={guideRows}>
        <SettingRow title={getServerBaseUrl()} description={health && serverVersion
          ? tr("guideHealth", serverVersion, health.rttMs ?? "—")
          : tr(health ? "serverOnline" : "guideHealthUnknown")}
          control={<Button disabled={checking} onClick={() => {
            setChecking(true);
            void onRefreshHealth().finally(() => setChecking(false));
          }}>{tr(checking ? "checking" : "guideRecheck")}</Button>} />
      </div>
      <p className={guideDescription}>{tr("guideTransport")}</p>
    </Card>
    {mode === "desktop" ? <>
      <Card>
        <h2 className="section-title">{tr("guideEnvironment")}</h2>
        <div className={guideRows}>
          <SettingRow title={tr("guideControllerOnly")} description={tr("guideControllerOnlyHelp")}
            control={<Switch checked={!hostAllowed} onChange={enabled => onHostAllowed(!enabled)} label={tr("guideControllerOnly")} />} />
        </div>
        {hostAllowed && <div className="space-y-2 border-t border-border pt-3">
          {platform === "windows" && <p className={guideDescription}>{tr("guideWindowsVirtualDisplay")}</p>}
          {macAccess
            ? <MacAccessPrompt access={macAccess} onOpenSettings={() => onNavigate("local-host")} />
            : platform === "macos" && <p className={guideDescription}>{tr("guideMacHostPermissions")}</p>}
          {(!macAccess || macAccess.permissions) &&
            <Button variant="secondary" size="sm" onClick={() => onNavigate("local-host")}>
              {tr("hostSettings")}
            </Button>}
        </div>}
        {hostAllowed && <>
          {platform === "windows" && <div className="mt-3 border-t border-border"><SettingRow title={tr("guideWindowsEncoderProbe")}
            description={encoderProbeComplete
              ? encoders?.length ? encoders.join(" · ") : tr(encoders ? "guideNoWindowsEncoder" : "guideWindowsProbeUnavailable")
              : tr("guideWindowsEncoderHelp")}
            control={<Button variant="secondary" disabled={checkingEncoders} onClick={async () => {
              setCheckingEncoders(true);
              setEncoders(await invokeTauri<string[]>("probe_hardware_encoders"));
              setEncoderProbeComplete(true);
              setCheckingEncoders(false);
            }}>{tr(checkingEncoders ? "checking" : "guideRecheck")}</Button>} /></div>}
          <p className={`mt-3 ${guideDescription}`}>{tr(platform === "macos" ? "guideMacLid" : platform === "linux" ? "guideLinuxPicker" : "guideWindowsFirewall")}</p>
        </>}
      </Card>
    </> : <Card>
      <h2 className="section-title">{tr("guideBrowser")}</h2>
      <div className={`${guideRows} divide-y divide-border `}>
        {browserChecks.map(([label, supported]) => <SettingRow key={label} title={label}
          control={<div className="flex justify-end">
            <BrowserCheckStatus status={supported === null ? "checking" : supported ? "guideSupported" : "unavailable"} />
          </div>} />)}
        <SettingRow title={tr("guideClipboard")} control={<div className="flex flex-wrap items-center justify-end gap-2">
          <Button variant="secondary" size="sm" disabled={checkingClipboard} onClick={async () => {
            setCheckingClipboard(true);
            try {
              await navigator.clipboard.readText();
              setClipboardReadable(true);
            } catch {
              setClipboardReadable(false);
            } finally {
              setCheckingClipboard(false);
            }
          }}>{tr(clipboardReadable === null ? "guideCheckClipboard" : "guideRecheckClipboard")}</Button>
          <span role="status"><BrowserCheckStatus status={checkingClipboard ? "checking"
            : clipboardReadable === null ? "guideNotChecked" : clipboardReadable ? "guideSupported" : "unavailable"} /></span>
        </div>} />
      </div>
    </Card>}
    <Card className="space-y-3">
      <h2 className="section-title">{tr("guideScenarios")}</h2>
      <div className="grid gap-3 sm:grid-cols-3">
        {(["office", "game", "unattended"] as const).map((scenario) => (
          <div key={scenario} className="flex flex-col rounded-md border border-border p-3">
            <h3 className="text-sm font-semibold">{tr(`guideScenario_${scenario}`)}</h3>
            <p className={`mt-1 flex-1 ${guideDescription}`}>{tr(`guideScenarioHelp_${scenario}`)}</p>
            {(scenario !== "unattended" || mode === "desktop") && <Button variant="secondary" size="xs" className="mt-3 self-start"
              onClick={() => onNavigate(scenario === "unattended" ? "local-host" : "stream-input")}>{tr("guideOpenSettings")}</Button>}
          </div>
        ))}
      </div>
    </Card>
    <Card className="space-y-3">
      <h2 className="section-title">{tr("guideTools")}</h2>
      <p className={guideDescription}>{tr(mode === "desktop" ? "guideToolsDesktop" : "guideToolsWeb")}</p>
      <p className={guideDescription}>{tr("guidePermissionBoundary")}</p>
      <Button variant="secondary" onClick={onFinish}>{tr("guideOpenDevices")}</Button>
    </Card>
    <Card className="space-y-2">
      <h2 className="section-title">{tr("guideShortcuts")}</h2>
      <p className={guideDescription}>{shortcutCopy.split(/([\u0001-\u0004])/).map((part, index) =>
        /^[\u0001-\u0004]$/.test(part) ? (
          <kbd key={index} className="rounded-sm border border-border bg-muted px-1 py-0.5 font-mono text-[11px]">
            {shortcutLabels[part.charCodeAt(0) - 1]}
          </kbd>
        ) : part,
      )}</p>
      {mode === "desktop" && <p className={guideDescription}>{tr(platform === "macos" ? "guideMacNativeShortcuts"
        : platform === "windows" ? "guideWindowsNativeShortcuts" : "guideLinuxNativeShortcuts")}</p>}
      <Button variant="secondary" onClick={() => void resetHints()}>{tr("guideResetStreamHint")}</Button>
      {resetStatus !== null && (
        <InlineFeedback tone={resetStatus ? "success" : "error"} className="text-xs">
          {tr(resetStatus ? "guideHintReset" : "guideHintResetFailed")}
        </InlineFeedback>
      )}
    </Card>
    <Card className="space-y-3">
      <h2 className="section-title">{tr("guideFaq")}</h2>
      {(["screen", "display", "audio", "forward", "wol"] as const).map(topic =>
        <details key={topic} className="group border-t border-border px-2 pt-3">
          <DisclosureRow className="text-sm font-medium">
            <span>{tr(`guideFaq_${topic}`)}</span>
          </DisclosureRow>
          <p className={`mt-2 ${guideDescription}`}>{tr(`guideFaqAnswer_${topic}`)}</p>
        </details>)}
    </Card>
  </div>;
}
