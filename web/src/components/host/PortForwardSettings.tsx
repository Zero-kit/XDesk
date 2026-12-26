import { useCallback, useEffect, useState } from "react";
import { useVisiblePoll } from "../../hooks/useVisiblePoll";
import { useSettingsPanelActive } from "../SettingsTabs";
import { tr } from "../../i18n";
import { invokeTauriStrict } from "../../lib/platform";
import { forwardError } from "../../lib/portForward";
import type { LocalHostConfig, ForwardSettings } from "../../lib/prefs";
import { Button, Input, SegmentedControl, SettingRow, Switch, Textarea } from "../ui";

type PolicyState = "applied" | "pending" | "inactive" | "failed";
interface PolicyUpdate {
  config: LocalHostConfig;
  state: PolicyState;
}

export function PortForwardSettings({ settings, onApplied }: {
  settings: ForwardSettings;
  onApplied: (config: LocalHostConfig) => void;
}) {
  const [draft, setDraft] = useState<ForwardSettings>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const [state, setState] = useState<PolicyState>();
  useEffect(() => {
    if (!saved) return;
    const timer = window.setTimeout(() => setSaved(false), 3000);
    return () => window.clearTimeout(timer);
  }, [saved]);

  const active = useSettingsPanelActive();
  const check = useCallback(async (signal: AbortSignal) => {
    try {
      const result = await invokeTauriStrict<PolicyUpdate>("get_port_forward_policy_status");
      if (!signal.aborted) setState(result.state);
    } catch {
      if (!signal.aborted) setState("pending");
    }
  }, []);
  useVisiblePoll(active && !pending, 1500, check);
  const policy = draft ?? settings;
  const edit = (value: Partial<ForwardSettings>) => {
    setDraft({ ...policy, ...value });
    setSaved(false);
  };
  const apply = async (next: ForwardSettings) => {
    setPending(true);
    setError("");
    setSaved(false);
    try {
      const result = await invokeTauriStrict<PolicyUpdate>("apply_port_forward_settings", { settings: next });
      setDraft(undefined);
      onApplied(result.config);
      setState(result.state);
      setSaved(result.state === "applied" || result.state === "inactive");
    } catch (failure) {
      setError(forwardError(failure, "forwardPolicyInvalid"));
    } finally {
      setPending(false);
    }
  };
  return (
    <section>
      <SettingRow
        title={tr("forwardPolicyTitle")}
        description={tr("forwardPolicyHint")}
        control={<Switch checked={settings.enabled} disabled={pending} label={tr("forwardConfiguredSwitch")}
          onChange={enabled => void apply({ ...settings, enabled })} />}
      />
      {settings.enabled && (
        <fieldset className="mb-4 min-w-0 space-y-3 rounded-md border border-light-border bg-light-surface-subtle p-3 dark:border-dark-border dark:bg-dark-surface-subtle" disabled={pending}>
          <SegmentedControl
            ariaLabel={tr("forwardAllowedAddresses")} value={policy.addresses || "loopback"}
            options={[
              { value: "loopback", label: tr("forwardLoopback") },
              { value: "lan", label: tr("forwardLAN") },
              { value: "custom", label: tr("forwardCustom") },
            ]}
            onChange={addresses => edit({ addresses })}
          />
          {policy.addresses === "custom" && (
            <label className="block space-y-1 text-xs"><span>{tr("forwardCIDRs")}</span>
              <Textarea rows={3} value={policy.cidrs} onChange={event => edit({ cidrs: event.target.value })}
                className="font-mono" />
            </label>
          )}
          <label className="block space-y-1 text-xs"><span>{tr("forwardPorts")}</span>
            <Input value={policy.ports} onChange={event => edit({ ports: event.target.value })} placeholder="80, 443, 3000-3999" />
          </label>
          <p className="text-xs text-light-muted-text dark:text-dark-muted-text">{tr("forwardHostHint")}</p>
          {draft && <Button variant="primary" disabled={pending} size="xs" onClick={() => void apply(policy)}>{tr("save")}</Button>}
        </fieldset>
      )}
      {(pending || saved || state === "pending" || state === "failed" || (state === "inactive" && settings.enabled) || error) && (
        <div className="space-y-1 pb-4">
          {pending && <p role="status" className="text-xs">{tr("forwardApplying")}</p>}
          {saved && <p role="status" className="text-xs text-emerald-text dark:text-online">{tr("forwardApplied")}</p>}
          {!pending && state === "pending" && <p role="status" className="text-xs text-warning-text dark:text-warning">{tr("forwardApplyTimeout")}</p>}
          {!pending && state === "failed" && <p role="alert" className="text-xs text-error-text dark:text-hud-danger">{tr("forwardPolicyRejected")}</p>}
          {!pending && state === "inactive" && settings.enabled && <p role="status" className="text-xs text-warning-text dark:text-warning">{tr("forwardPolicyInactive")}</p>}
          {error && <p role="alert" className="text-xs text-error-text dark:text-hud-danger">{error}</p>}
        </div>
      )}
    </section>
  );
}
