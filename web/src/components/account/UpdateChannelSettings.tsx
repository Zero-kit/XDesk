import { createContext, useContext, useState } from "react";
import { tr } from "../../i18n/index.ts";
import { saveDefaultUpdateChannel } from "../../lib/api";
import { UpdatePolicyContext } from "../../hooks/useUpdatePolicies";
import type { UpdateChannel } from "../../lib/updater";
import { Button, Card, SegmentedControl, SettingRow } from "../ui";

export const UpdateChannelContext = createContext<{
  channel: UpdateChannel;
  disabled: boolean;
  select: (channel: UpdateChannel) => void;
} | null>(null);

function ChannelControl({ value, onChange, label, disabled }: {
  value: UpdateChannel;
  onChange: (channel: UpdateChannel) => void;
  label: string;
  disabled: boolean;
}) {
  return (
    <SegmentedControl ariaLabel={label} value={value} onChange={onChange} options={[
      { value: "stable", label: tr("stableChannel"), disabled },
      { value: "preview", label: tr("previewChannel"), disabled },
    ]} />
  );
}

export function UpdateChannelSettings() {
  const settings = useContext(UpdateChannelContext);
  const policies = useContext(UpdatePolicyContext);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  if (!policies) return null;
  if (!policies.snapshot) {
    return policies.bindingError ? (
      <Card>
        <p role="alert" className="mt-2 pt-2 text-xs text-error-text dark:text-hud-danger">{policies.bindingError}</p>
      </Card>
    ) : null;
  }

  const local = policies.local;
  const temporary = local && !local.update_channel_locked && settings?.channel !== local.effective_update_channel;

  async function saveDefault(channel: UpdateChannel) {
    setSaving(true);
    setError("");
    try {
      await saveDefaultUpdateChannel(channel);
      await policies?.refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("requestFailed"));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Card className="divide-y divide-light-border dark:divide-dark-border">
      <div className={settings && local ? "pb-2" : undefined}><SettingRow title={tr("accountUpdateChannel")} description={tr("accountUpdateChannelHelp")} control={
        <ChannelControl value={policies.snapshot.account_update_channel} onChange={saveDefault}
          label={tr("accountUpdateChannel")} disabled={saving} />
      } /></div>
      {settings && local && (
        <div className="space-y-2 pt-2">
          <SettingRow title={tr("localUpdateChannel")}
            description={local.update_channel_locked ? tr("updateChannelLocked") : temporary ? tr("temporaryUpdateChannel")
              : local.update_channel ? tr("deviceUpdateChannelOverride") : tr("localChannelFollowsAccount")}
            control={<ChannelControl value={settings.channel} onChange={settings.select}
              label={tr("localUpdateChannel")} disabled={settings.disabled} />} />
          {temporary && (
            <Button variant="secondary" size="sm" className="self-start" disabled={settings.disabled}
              onClick={() => settings.select(local.effective_update_channel)}>
              {tr(local.update_channel ? "restoreUpdateChannel" : "followAccountChannel")}
            </Button>
          )}
        </div>
      )}
      {(error || policies.bindingError) && <p role="alert" className="mt-2 pt-2 text-xs text-error-text dark:text-hud-danger">{error || policies.bindingError}</p>}
    </Card>
  );
}
