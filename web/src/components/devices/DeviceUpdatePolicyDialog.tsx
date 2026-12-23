import * as Dialog from "@radix-ui/react-dialog";
import { useContext, useState } from "react";
import { UpdatePolicyContext } from "../../hooks/useUpdatePolicies";
import { tr } from "../../i18n/index.ts";
import { saveDeviceUpdatePolicy, type DeviceUpdatePolicy } from "../../lib/api";
import { Button, SegmentedControl, Switch } from "../ui";

export function DeviceUpdatePolicyDialog({ name, version, policy, onClose }: {
  name: string;
  version?: string;
  policy: DeviceUpdatePolicy;
  onClose: () => void;
}) {
  const policies = useContext(UpdatePolicyContext);
  const [channel, setChannel] = useState(policy.update_channel);
  const [locked, setLocked] = useState(policy.update_channel_locked);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const status = policy.reported_update_channel_rev === null ? "updatePolicyUnreported"
    : policy.reported_update_channel_rev < policy.update_channel_rev ? "updatePolicyPending"
    : policy.reported_update_channel === policy.effective_update_channel ? "updatePolicyApplied" : "updatePolicyModified";

  async function save() {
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
        <Dialog.Content className="fixed left-1/2 top-1/2 z-50 flex w-[calc(100%-2rem)] max-w-sm flex-col gap-4 rounded-lg border border-light-border bg-light-surface p-5 shadow-xl [translate:-50%_-50%] dark:border-dark-border dark:bg-dark-surface">
          <Dialog.Title className="section-title">{tr("updateManagement")}</Dialog.Title>
          <Dialog.Description className="text-sm text-light-muted-text dark:text-dark-muted-text">
            {[name, policy.reported_update_version || version, policy.reported_update_channel && tr(
              policy.reported_update_channel === "preview" ? "previewChannel" : "stableChannel",
            ), tr(status)].filter(Boolean).join(" · ")}
          </Dialog.Description>
          <SegmentedControl ariaLabel={tr("updateChannel")} value={channel}
            onChange={value => { setChannel(value); if (!value) setLocked(false); }}
            options={[
              { value: "", label: tr("followAccountChannel"), disabled: saving },
              { value: "stable", label: tr("stableChannel"), disabled: saving },
              { value: "preview", label: tr("previewChannel"), disabled: saving },
            ]} />
          {channel && <label className="flex items-center justify-between gap-2 text-sm">
            {tr("lockUpdateChannel")}
            <Switch checked={locked} onChange={next => { if (!saving) setLocked(next); }} label={tr("lockUpdateChannel")} />
          </label>}
          {error && <p role="alert" className="text-xs text-error-text dark:text-hud-danger">{error}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={onClose} disabled={saving}>{tr("cancel")}</Button>
            <Button variant="primary" onClick={() => void save()} disabled={saving}>{tr("save")}</Button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
