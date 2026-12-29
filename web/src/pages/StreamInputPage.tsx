import { hdrCompatible } from "../lib/videoNegotiation";
import { tr } from "../i18n/index.ts";
import { BriefcaseBusiness, Gamepad2, WifiLow } from "lucide-react";
import { Card, DisclosureRow, SegmentedControl, Select, SettingRow, Switch } from "../components/ui";
import { hasHDR10Viewer, primaryShortcut, ClientMode } from "../lib/platform";
import { VIDEO_LIMITS_KBPS } from "../lib/product";
import { getTargetBitrateKbps, hourlyVideoMB, selectedVideoProfile, videoProfiles } from "../lib/streamPresets";
import { ControllerPreferences, FPS_CAPS, QUALITY_OPTIONS } from "../lib/prefs";

const profiles = [
  ["office", BriefcaseBusiness, "profileOffice", "profileOfficeHelp"],
  ["gaming", Gamepad2, "profileGaming", "profileGamingHelp"],
  ["limited", WifiLow, "profileLimited", "profileLimitedHelp"],
] as const;

interface StreamInputPageProps {
  mode: ClientMode;
  prefs: ControllerPreferences;
  onChange: (next: ControllerPreferences) => void;
}

export function StreamInputPage({ mode, prefs, onChange }: StreamInputPageProps) {
  const selected = selectedVideoProfile(prefs);
  const hdrAllowed = hdrCompatible(prefs);
  const direct = getTargetBitrateKbps(prefs.quality, false, prefs.videoLimitKbps);
  const relay = getTargetBitrateKbps(prefs.quality, true, prefs.videoLimitKbps);
  const maxRate = prefs.transportMode === "auto" ? direct : relay;
  const estimatedMB = hourlyVideoMB(maxRate);
  const usage = estimatedMB < 1000 ? `${estimatedMB} MB` : `${Number((estimatedMB / 1000).toFixed(2))} GB`;
  const update = <K extends keyof ControllerPreferences>(key: K, val: ControllerPreferences[K]) => {
    onChange({ ...prefs, [key]: val });
  };

  return (
    <div className="settings-page">
      <p className="secondary-text">{tr("streamSettingsHelp")}</p>
      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="section-title">{tr("videoDefaults")}</h2>
          <p className="secondary-text">{tr("videoDefaultsHelp")}</p>
        </header>

        <div role="group" aria-label={tr("streamScenarios")} className="grid gap-2 sm:grid-cols-3">
          {profiles.map(([id, Icon, title, help]) => (
            <button key={id} type="button" aria-pressed={selected === id}
              onClick={() => onChange({ ...prefs, ...videoProfiles[id] })}
              className="flex flex-col gap-1.5 rounded-lg border border-border px-3 py-3 text-left hover:bg-muted aria-pressed:border-primary aria-pressed:bg-muted">
              <span className="flex items-center gap-2 text-sm font-medium">
                <Icon className="size-4" aria-hidden />{tr(title)}
              </span>
              <span className="secondary-text">{tr(help)}</span>
            </button>
          ))}
        </div>
        <details className="border-t border-border pt-2">
          <DisclosureRow className="mx-0 text-sm font-medium">
            {tr("advancedVideo")}
            <span className="text-xs font-normal text-muted-foreground">
              {!selected && tr("profileCustom") + " · "}{tr("profileLimits", prefs.fpsCap, maxRate / 1000)}
            </span>
          </DisclosureRow>
          <div className="divide-y divide-border border-t border-border">
            <SettingRow
              title={tr("connectionMode")}
              description={tr("connectionModeHelp")}
              control={
                <SegmentedControl
                  ariaLabel={tr("connectionMode")}
                  value={prefs.transportMode}
                  onChange={(v) => update("transportMode", v)}
                  options={[
                    { value: "auto", label: tr("autoLabel") },
                    { value: "turn", label: tr("turnRelay") },
                    { value: "ws-relay", label: tr("wsRelay") },
                  ]}
                />
              }
            />
            <SettingRow
              title={tr("qualityPreset")}
              wideControl
              description={prefs.transportMode === "auto" ? tr("qualityRouteRates", direct / 1000, relay / 1000) : tr("qualityRelayRate", relay / 1000)}
              control={
                <SegmentedControl
                  ariaLabel={tr("qualityPreset")}
                  value={prefs.quality}
                  onChange={(v) => update("quality", v)}
                  options={QUALITY_OPTIONS}
                />
              }
            />
            <SettingRow
              title={tr("videoLimit")}
              description={tr("videoLimitHelp", maxRate / 1000, usage)}
              control={
                <Select
                  className="w-full sm:w-40"
                  aria-label={tr("videoLimit")}
                  data-tip={tr("localVideoLimit")}
                  value={String(prefs.videoLimitKbps)}
                  onValueChange={(v) => update("videoLimitKbps", Number(v))}
                  options={[
                    { value: "0", label: tr("useQualityPreset") },
                    ...VIDEO_LIMITS_KBPS.map(rate => ({
                      value: String(rate), label: `${rate / 1000} Mbps`,
                    })),
                  ]}
                />
              }
            />
            <SettingRow
              title={tr("adaptiveBitrateAbr")}
              description={tr("abrHelp")}
              control={
                <Switch
                  checked={prefs.abrEnabled}
                  onChange={(v) => update("abrEnabled", v)}
                  label={tr("adaptiveBitrateLabel")}
                />
              }
            />
            <SettingRow
              title={tr("frameRateLimit") + " (FPS)"}
              description={tr("fpsHelp")}
              control={
                <SegmentedControl
                  ariaLabel={tr("frameRateLimit")}
                  value={prefs.fpsCap}
                  onChange={(v) => update("fpsCap", v)}
                  options={FPS_CAPS.map(value => ({ value, label: String(value), mono: true }))}
                />
              }
            />
            <SettingRow
              title={tr("preferredCodec")}
              description={tr(prefs.chroma === "444" ? "codec444Help" : "codecHelp")}
              control={
                <SegmentedControl
                  ariaLabel={tr("preferredCodec")}
                  value={prefs.codec}
                  onChange={(v) => update("codec", v)}
                  options={[
                    { value: "auto", label: tr("autoLabel") },
                    { value: "av1", label: "AV1", mono: true },
                    { value: "h265", label: "H.265", mono: true },
                    { value: "h264", label: "H.264", mono: true },
                  ]}
                />
              }
            />
            {hasHDR10Viewer(mode) && (
              <SettingRow
                title={tr("hdr10Label")}
                description={tr(hdrAllowed ? "hdr10Help" : "hdr10Incompatible")}
                control={
                  <Switch
                    label={tr("hdr10Label")}
                    checked={prefs.hdr10 && hdrAllowed}
                    disabled={!hdrAllowed}
                    onChange={enabled => update("hdr10", enabled)}
                  />
                }
              />
            )}
            <SettingRow
              title={tr("chromaSampling")}
              description={tr("chromaSamplingHelp")}
              control={
                <SegmentedControl
                  ariaLabel={tr("chromaSampling")}
                  value={prefs.chroma}
                  onChange={(v) => update("chroma", v)}
                  options={[
                    { value: "420", label: tr("label420Gaming"), mono: true },
                    { value: "444", label: tr("label444Text"), mono: true },
                  ]}
                />
              }
            />
          </div>
        </details>
      </Card>

      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="section-title">{mode === "desktop" ? tr("smartMouseNativeInputDesktop") : tr("browserMouseShortcuts")}</h2>
          <p className="text-[13px] text-muted-foreground">
            {mode === "desktop" ? tr("nativeInputHelp") : tr("browserInputHelp")}
          </p>
        </header>

        <div className="divide-y divide-border border-t border-border">
          <SettingRow
            title={tr("smartMouseMode")}
            wideControl
            description={mode === "desktop" ? tr("smartMouseDesktopHelp") : tr("smartMouseHelp")}
            control={
              <SegmentedControl
                ariaLabel={tr("smartMouseMode")}
                value={prefs.smartMouseMode}
                onChange={(v) => update("smartMouseMode", v)}
                options={[
                  { value: "auto", label: tr("autoRecommended") },
                  { value: "relative", label: tr("forceRelative") },
                  { value: "absolute", label: tr("forceAbsolute") },
                ]}
              />
            }
          />
          {mode !== "desktop" && (
            <>
              <SettingRow
                title={tr("rawInputUnadjustedmovement")}
                description={tr("rawInputHelp")}
                control={
                  <Switch
                    checked={prefs.unadjustedMovement}
                    onChange={(v) => update("unadjustedMovement", v)}
                    label={tr("rawInput")}
                  />
                }
              />
              <SettingRow
                title={tr("batchHighRateInput")}
                description={tr("highRateInputHelp")}
                control={
                  <SegmentedControl
                    ariaLabel={tr("batchHighRateInput")}
                    value={prefs.pollingAggregationMs}
                    onChange={(v) => update("pollingAggregationMs", v)}
                    options={[
                      { value: 2, label: "2ms", mono: true },
                      { value: 3, label: "3ms", mono: true },
                      { value: 4, label: "4ms", mono: true },
                    ]}
                  />
                }
              />
              <SettingRow
                title={tr("fullScreenKeyCaptureKeyboardLock")}
                description={tr("keyboardLockHelp")}
                control={
                  <Switch
                    checked={prefs.keyboardLock}
                    onChange={(v) => update("keyboardLock", v)}
                    label={tr("fullScreenKeyCapture")}
                  />
                }
              />
            </>
          )}
          <SettingRow
            title={tr("swapCmdCtrlAcrossPlatforms")}
            description={tr("swapKeysHelp")}
            control={
              <SegmentedControl
                ariaLabel={tr("swapCmdCtrlAcrossPlatforms")}
                value={prefs.cmdCtrlSwap}
                onChange={(v) => update("cmdCtrlSwap", v)}
                options={[
                  { value: "auto", label: tr("autoLabel") },
                  { value: "on", label: tr("swap") },
                  { value: "off", label: tr("keepOriginal") },
                ]}
              />
            }
          />
        </div>
      </Card>

      {/* Card 3: 声音与剪贴板 */}
      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="section-title">{tr("audioClipboard")}</h2>
          <p className="text-[13px] text-muted-foreground">
            {tr("clipboardAccessHelp")}
          </p>
        </header>

        <div className="divide-y divide-border border-t border-border">
          <SettingRow
            title={tr("enableRemoteAudioByDefault")}
            description={tr("audioDefaultHelp")}
            control={
              <Switch
                checked={prefs.defaultAudioOn}
                onChange={(v) => update("defaultAudioOn", v)}
                label={tr("enableRemoteAudioByDefault")}
              />
            }
          />
          <SettingRow
            title={mode === "desktop" ? tr("automaticTwoWayClipboardSync") : tr("browserClipboardSync")}
            wideControl={mode === "web"}
            description={mode === "desktop" ? tr("clipboardSyncHelp", primaryShortcut("V")) : tr("plainTextSyncSupported")}
            control={
              mode === "desktop" ? (
                <SegmentedControl
                  ariaLabel={tr("automaticTwoWayClipboardSync")}
                  value={prefs.desktopClipboardMode}
                  onChange={(v) => update("desktopClipboardMode", v)}
                  options={[
                    { value: "text_only", label: tr("textOnly") },
                    { value: "text_image", label: tr("textAndImages") },
                    { value: "off", label: tr("off") },
                  ]}
                />
              ) : (
                <SegmentedControl
                  ariaLabel={tr("browserClipboardSync")}
                  value={prefs.webClipboardMode}
                  onChange={(v) => update("webClipboardMode", v)}
                  options={[
                    { value: "auto_focus", label: tr("syncOnFocusOrPasteDefault") },
                    { value: "manual_only", label: tr("manualSyncOnly") },
                    { value: "off", label: tr("off") },
                  ]}
                />
              )
            }
          />
        </div>
      </Card>
    </div>
  );
}
