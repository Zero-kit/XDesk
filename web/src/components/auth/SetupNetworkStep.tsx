import { tr } from "../../i18n/index.ts";
import React, { useState } from "react";
import { Button, InlineFeedback, Input, Switch } from "../ui";
import { AdminSettings } from "../../lib/api";
import { copyText } from "../../lib/copyText";
import { isLoopbackServerUrl, normalizeServerUrl } from "../../lib/platform";

interface SetupNetworkStepProps {
  adminCfg: AdminSettings | null;
  serverUrl: string;
  publicHost: string;
  turnPublicPort: string;
  closeRegAfterSetup: boolean;
  saving: boolean;
  error: string;
  onPublicHostChange: (v: string) => void;
  onTurnPortChange: (v: string) => void;
  onCloseRegChange: (v: boolean) => void;
  onSkip: () => void;
  onSubmit: (e: React.FormEvent) => void;
}

export function SetupNetworkStep({
  adminCfg,
  serverUrl,
  publicHost,
  turnPublicPort,
  closeRegAfterSetup,
  saving,
  error,
  onPublicHostChange,
  onTurnPortChange,
  onCloseRegChange,
  onSkip,
  onSubmit,
}: SetupNetworkStepProps) {
  const [accessDraft, setAccessDraft] = useState(() => {
    const url = normalizeServerUrl(serverUrl);
    return url && !isLoopbackServerUrl(url) ? url : "";
  });
  const [copyHint, setCopyHint] = useState("");
  const accessUrl = normalizeServerUrl(accessDraft);
  const localAddress = accessUrl !== null && isLoopbackServerUrl(accessUrl);

  const isPrivateRelay = Boolean(
    adminCfg?.relay_ip &&
      /^(10\.|127\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(adminCfg.relay_ip),
  );

  return (
    <form key="step-2" className="flex flex-col gap-4 animate-page-enter" onSubmit={onSubmit}>
      <div className="flex flex-col gap-1.5">
        <label className="flex flex-col gap-1.5 text-[12px] font-medium text-card-foreground">
          {tr("setupDeviceAddress")}
          <Input
            inputMode="url"
            value={accessDraft}
            onChange={event => {
              setAccessDraft(event.target.value);
              setCopyHint("");
            }}
            placeholder="https://desk.example.com"
            className="font-mono text-[12px]"
          />
        </label>
        <p className="text-[11px] text-muted-foreground">
          {tr(!accessDraft || localAddress ? "setupDeviceAddressLocal" : "setupDeviceAddressHelp")}
        </p>
        <div className="flex items-center gap-2">
          <Button
            size="xs"
            disabled={!accessUrl || localAddress}
            onClick={async () => {
              if (!accessUrl || localAddress) return;
              try {
                await copyText(accessUrl);
                setCopyHint(tr("copied"));
              } catch {
                setCopyHint(tr("copyPermissionError"));
              }
            }}
          >
            {tr("setupCopyDeviceAddress")}
          </Button>
          <span role="status" className="text-[11px] text-muted-foreground">{copyHint}</span>
        </div>
      </div>

      {adminCfg && (
        <div className="rounded-lg border border-border bg-muted px-3.5 py-2.5 flex flex-col gap-1.5 text-[12px]">
          <div className="flex items-start justify-between gap-2">
            <span className="text-muted-foreground shrink-0">{tr("detectTurnSettings")}</span>
            <span className="font-mono text-card-foreground break-all text-right">
              {adminCfg.effective_turn_url || "—"}
            </span>
          </div>
          {adminCfg.relay_ip && (
            <div className="flex items-start justify-between gap-2">
              <span className="text-muted-foreground shrink-0">Relay IP</span>
              <span className="font-mono text-card-foreground break-all text-right">
                {adminCfg.relay_ip} · UDP {adminCfg.turn_port_range || "—"}
              </span>
            </div>
          )}
          {isPrivateRelay && (
            <p className="text-[11px] text-warning-text pt-0.5">
              {tr("setupRelayWarning")}
            </p>
          )}
        </div>
      )}

      <label className="flex flex-col gap-1.5">
        <span className="text-[12px] font-medium text-card-foreground">
          {tr("publicDomainIpOptional")}
        </span>
        <Input
          type="text"
          value={publicHost}
          onChange={(e) => onPublicHostChange(e.target.value)}
          placeholder={tr("detectedHostHint")}
          className="font-mono text-[12px]"
        />
      </label>

      <label className="flex flex-col gap-1.5">
        <span className="text-[12px] font-medium text-card-foreground">
          {tr("publicStunTurnPortOptional")}
        </span>
        <Input
          type="text"
          inputMode="numeric"
          value={turnPublicPort}
          onChange={(e) => onTurnPortChange(e.target.value)}
          placeholder={tr("setupPortHint")}
          className="font-mono text-[12px]"
        />
      </label>

      <div className="flex items-center justify-between gap-3 py-1">
        <div className="flex flex-col gap-0.5">
          <span className="text-[13px] font-medium text-card-foreground">
            {tr("disableRegistrationRecommended")}
          </span>
          <span className="text-[11px] text-muted-foreground">
            {tr("disableRegistrationHelp")}
          </span>
        </div>
        <Switch
          checked={closeRegAfterSetup}
          onChange={onCloseRegChange}
          label={tr("disableRegistration")}
        />
      </div>

      {error && (
        <InlineFeedback tone="error" className="px-3 py-2 rounded-md border border-error-border bg-error-surface text-xs animate-panel-enter">
          {error}
        </InlineFeedback>
      )}

      <div className="flex flex-wrap items-center justify-end gap-2.5 pt-1">
        <Button variant="secondary" size="md" disabled={saving} onClick={onSkip}>
          {tr("skip")}
        </Button>
        <Button type="submit" variant="primary" size="md" disabled={saving} className="h-auto min-h-9 max-w-full flex-1 whitespace-normal py-1.5 text-center">
          {saving ? tr("saving") : tr("finishSetupAndContinue")}
        </Button>
      </div>
    </form>
  );
}
