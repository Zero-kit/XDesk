import * as Dialog from "@radix-ui/react-dialog";
import { useContext, useState } from "react";
import { UpdatePolicyContext } from "../../hooks/useUpdatePolicies";
import { tr } from "../../i18n/index.ts";
import { saveDeviceUpdatePolicy, type DeviceUpdatePolicy } from "../../lib/api";
import { Button, SegmentedControl, Switch } from "../ui";

export function DeviceUpdatePolicyDialog({ name, version, policy, unavailableReason, onClose }: {
  name: string;
  version?: string;
  policy?: DeviceUpdatePolicy;
  unavailableReason: string;
  onClose: () => void;
}) {
  const policies = useContext(UpdatePolicyContext);
  const [channel, setChannel] = useState<DeviceUpdatePolicy["update_channel"]>(policy?.update_channel ?? "");
  const [locked, setLocked] = useState(policy?.update_channel_locked ?? false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const status = !policy || policy.reported_update_channel_rev === null ? "updatePolicyUnreported"
    : policy.reported_update_channel_rev < policy.update_channel_rev ? "updatePolicyPending"
    : policy.reported_update_channel === policy.effective_update_channel ? "updatePolicyApplied" : "updatePolicyModified";

  const changed = !!policy && (channel !== policy.update_channel || locked !== policy.update_channel_locked);
  const canSave = changed || status === "updatePolicyModified";
  const accountDefault = policies?.snapshot?.account_update_channel;
  const statusClass = status === "updatePolicyApplied"
    ? "bg-emerald-surface text-emerald-text dark:bg-online/15 dark:text-online"
    : status === "updatePolicyPending"
      ? "bg-warning/15 text-warning-text dark:text-warning"
      : "bg-light-surface dark:bg-dark-surface text-light-muted-text dark:text-dark-muted-text";

  async function save() {
    if (!policy || !canSave || saving) return;
    setSaving(true);
    setError("");
    try {
      await saveDeviceUpdatePolicy(policy.device_id, channel, locked);
      await policies?.refresh();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("requestFailed"));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog.Root open onOpenChange={open => { if (!open && !saving) onClose(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/50 backdrop-blur-sm animate-backdrop-enter" />
        <Dialog.Content className="fixed left-1/2 top-1/2 z-50 flex max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-sm flex-col gap-4 overflow-y-auto rounded-xl border border-light-border bg-light-surface p-5 shadow-xl animate-modal-enter [translate:-50%_-50%] dark:border-dark-border dark:bg-dark-surface [&>*]:shrink-0">
          <Dialog.Title className="section-title">{tr("updateChannel")}</Dialog.Title>
          <Dialog.Description asChild>
            {policy ? (
              <div className="space-y-2">
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-md bg-light-surface-subtle p-3 dark:bg-dark-surface-subtle">
                  <div className="min-w-0">
                    <div className="break-words text-sm font-medium">{name}</div>
                    <div className="break-all font-mono text-xs text-light-muted-text dark:text-dark-muted-text">
                      {policy.reported_update_version || version}
                    </div>
                  </div>
                  <span className={`rounded-full px-2 py-1 text-xs ${statusClass}`}>{tr(status)}</span>
                </div>
                <p className="text-xs text-light-muted-text dark:text-dark-muted-text">
                  {policy.reported_update_channel
                    ? tr("deviceReportedChannel", tr(policy.reported_update_channel === "preview" ? "previewChannel" : "stableChannel"))
                    : tr("remoteUpdateChannelUnknown")}
                </p>
              </div>
            ) : (
              <p className="text-sm text-light-muted-text dark:text-dark-muted-text">{unavailableReason}</p>
            )}
          </Dialog.Description>
          {policy ? (
            <>
              <SegmentedControl ariaLabel={tr("updateChannel")} value={channel}
                onChange={value => { setChannel(value); if (!value) setLocked(false); }}
                options={[
                  { value: "", label: tr("followAccountChannel"), disabled: saving },
                  { value: "stable", label: tr("stableChannel"), disabled: saving },
                  { value: "preview", label: tr("previewChannel"), disabled: saving },
                ]} />
              {!channel && accountDefault && (
                <p className="text-xs text-light-muted-text dark:text-dark-muted-text">
                  {tr("accountDefaultChannelPreview", tr(accountDefault === "preview" ? "previewChannel" : "stableChannel"))}
                </p>
              )}
              {channel && <label className="flex items-center justify-between gap-2 text-sm">
                {tr("lockUpdateChannel")}
                <Switch checked={locked} onChange={next => { if (!saving) setLocked(next); }} label={tr("lockUpdateChannel")} />
              </label>}
              {error && <p role="alert" className="text-xs text-error-text dark:text-hud-danger">{error}</p>}
              <div className="flex justify-end gap-2">
                <Button variant="secondary" onClick={onClose} disabled={saving}>{tr("cancel")}</Button>
                <Button variant="primary" onClick={() => void save()} disabled={saving || !canSave}>
                  {tr(changed || status !== "updatePolicyModified" ? "save" : "resendUpdatePolicy")}
                </Button>
              </div>
            </>
          ) : (
            <Button variant="secondary" className="self-end" onClick={onClose}>{tr("close")}</Button>
          )}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
