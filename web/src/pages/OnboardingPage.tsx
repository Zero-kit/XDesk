import { useEffect, useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { tr } from "../i18n/index.ts";
import type { NavTab } from "../components/AppShell";
import { Button, Card, SettingRow, Switch } from "../components/ui";
import type { HealthInfo } from "../lib/api";
import { getServerBaseUrl, invokeTauri, invokeTauriStrict, localPlatform, primaryShortcut, type ClientMode } from "../lib/platform";

const onboardingKey = "xdesk-onboarding-complete";
const guideDescription = "text-xs leading-relaxed text-light-muted-text dark:text-dark-muted-text";
export const streamHintKey = "xdesk-stream-hint-seen";

export function needsOnboarding() {
  try { return localStorage.getItem(onboardingKey) !== "1"; }
  catch { return false; }
}

export function completeOnboarding() {
  try { localStorage.setItem(onboardingKey, "1"); }
  catch { /* A browser storage policy must never block navigation. */ }
}

interface Props {
  mode: ClientMode;
  health: HealthInfo | null;
  onRefreshHealth: () => Promise<void>;
  firstRun: boolean;
  onNavigate: (tab: NavTab) => void;
  hostAllowed: boolean;
  onHostAllowed: (allowed: boolean) => void;
  hostSettings: ReactNode;
}

export function OnboardingPage({ mode, health, onRefreshHealth, firstRun, onNavigate, hostAllowed, onHostAllowed, hostSettings }: Props) {
  const [checking, setChecking] = useState(false);
  const [showSettings, setShowSettings] = useState(firstRun);
  const [clipboardReadable, setClipboardReadable] = useState<boolean | null>(null);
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

  return <div className="settings-page w-full space-y-4">
    {firstRun && <Card className="flex flex-wrap items-center justify-between gap-3">
      <div><h2 className="section-title">{tr("guideWelcome")}</h2><p className={guideDescription}>{tr("guideWelcomeHelp")}</p></div>
      <div className="flex gap-2">
        <Button variant="secondary" onClick={() => onNavigate("devices")}>{tr("guideLater")}</Button>
        <Button onClick={() => onNavigate("devices")}>{tr("guideOpenDevices")}</Button>
      </div>
    </Card>}
    <Card>
      <h2 className="section-title">{tr("guideConnection")}</h2>
      <SettingRow title={getServerBaseUrl()} description={health
        ? tr("guideHealth", health.version.replace(/^v/, ""), health.rttMs ?? "—")
        : tr("guideHealthUnknown")}
        control={<Button disabled={checking} onClick={() => {
          setChecking(true);
          void onRefreshHealth().finally(() => setChecking(false));
        }}>{tr(checking ? "checking" : "guideRecheck")}</Button>} />
      <p className={guideDescription}>{tr("guideTransport")}</p>
    </Card>
    {mode === "desktop" ? <>
      <Card>
        <h2 className="section-title">{tr("guideEnvironment")}</h2>
        <SettingRow title={tr("guideControllerOnly")} description={tr("guideControllerOnlyHelp")}
          control={<Switch checked={!hostAllowed} onChange={enabled => onHostAllowed(!enabled)} label={tr("guideControllerOnly")} />} />
        {hostAllowed && <div className="border-t border-light-border pt-3 dark:border-dark-border">
          <Button variant="secondary" size="sm" onClick={() => setShowSettings(v => !v)} aria-expanded={showSettings}>
            {tr(showSettings ? "guideHideEnvironment" : "guideOpenEnvironment")}
          </Button>
        </div>}
        {hostAllowed && showSettings && <>
          {platform === "windows" && <SettingRow title={tr("guideWindowsEncoderProbe")}
            description={encoderProbeComplete
              ? encoders?.length ? encoders.join(" · ") : tr(encoders ? "guideNoWindowsEncoder" : "guideWindowsProbeUnavailable")
              : tr("guideWindowsEncoderHelp")}
            control={<Button variant="secondary" disabled={checkingEncoders} onClick={async () => {
              setCheckingEncoders(true);
              setEncoders(await invokeTauri<string[]>("probe_hardware_encoders"));
              setEncoderProbeComplete(true);
              setCheckingEncoders(false);
            }}>{tr(checkingEncoders ? "checking" : "guideRecheck")}</Button>} />}
          <p className={`mt-3 ${guideDescription}`}>{tr(platform === "macos" ? "guideMacLid" : platform === "linux" ? "guideLinuxPicker" : "guideWindowsFirewall")}</p>
        </>}
      </Card>
      {hostAllowed && showSettings && hostSettings}
    </> : <Card>
      <h2 className="section-title">{tr("guideBrowser")}</h2>
      {browserChecks.map(([label, supported]) => <SettingRow key={label} title={label}
        control={<span className="text-sm">{tr(supported === null ? "checking" : supported ? "guideSupported" : "unavailable")}</span>} />)}
      <SettingRow title={tr("guideClipboard")} description={clipboardReadable === null ? undefined
        : tr(clipboardReadable ? "guideSupported" : "unavailable")}
        control={<Button variant="secondary" onClick={() => {
          if (!navigator.clipboard?.readText) { setClipboardReadable(false); return; }
          void navigator.clipboard.readText().then(() => setClipboardReadable(true), () => setClipboardReadable(false));
        }}>{tr("guideRecheck")}</Button>} />
    </Card>}
    <Card className="space-y-3">
      <h2 className="section-title">{tr("guideScenarios")}</h2>
      <div className="grid gap-3 sm:grid-cols-3">
        {(["office", "game", "unattended"] as const).map((scenario) => (
          <div key={scenario} className="flex flex-col rounded-md border border-light-border p-3 dark:border-dark-border">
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
      <Button variant="secondary" onClick={() => onNavigate("devices")}>{tr("guideOpenDevices")}</Button>
    </Card>
    <Card className="space-y-2">
      <h2 className="section-title">{tr("guideShortcuts")}</h2>
      <p className={guideDescription}>{tr("guideStreamShortcuts", primaryShortcut("H", true), primaryShortcut("I", true))}</p>
      {mode === "desktop" && <p className={guideDescription}>{tr(platform === "macos" ? "guideMacNativeShortcuts"
        : platform === "windows" ? "guideWindowsNativeShortcuts" : "guideLinuxNativeShortcuts")}</p>}
      <Button variant="secondary" onClick={() => void resetHints()}>{tr("guideResetStreamHint")}</Button>
      {resetStatus !== null && <p role="status" className="text-sm">{tr(resetStatus ? "guideHintReset" : "guideHintResetFailed")}</p>}
    </Card>
    <Card className="space-y-3">
      <h2 className="section-title">{tr("guideFaq")}</h2>
      {(["screen", "display", "audio", "forward", "wol"] as const).map(topic =>
        <details key={topic} className="group border-t border-light-border pt-3 dark:border-dark-border">
          <summary className="flex cursor-pointer select-none list-none items-center justify-between gap-2 text-sm font-medium [&::-webkit-details-marker]:hidden">
            <span>{tr(`guideFaq_${topic}`)}</span>
            <ChevronRight aria-hidden="true" className="size-4 shrink-0 text-light-muted-text transition-transform group-open:rotate-90 dark:text-dark-muted-text" />
          </summary>
          <p className={`mt-2 ${guideDescription}`}>{tr(`guideFaqAnswer_${topic}`)}</p>
        </details>)}
    </Card>
  </div>;
}
