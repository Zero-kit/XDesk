import * as Dialog from "@radix-ui/react-dialog";
import { useContext, useEffect, useState } from "react";
import { UpdatePolicyContext } from "../../hooks/useUpdatePolicies";
import { tr } from "../../i18n/index.ts";
import { serverMessage } from "../../i18n/errors.ts";
import { cancelDeviceUpdateTask, createDeviceUpdateTask, fetchDeviceUpdateTask, saveDeviceUpdatePolicy, type DeviceUpdatePolicy, type DeviceUpdateTask } from "../../lib/api";
import { UpdateTaskBadge } from "./UpdateTaskBadge";
import { Button, ConfirmDialog, SegmentedControl, Switch } from "../ui";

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
  const [task, setTask] = useState<DeviceUpdateTask | null>(null);
  const [taskBusy, setTaskBusy] = useState(false);
  const [endWaitingFor, setEndWaitingFor] = useState<DeviceUpdateTask | null>(null);
  const deviceId = policy?.device_id;
  useEffect(() => {
    if (!deviceId) return;
    let disposed = false;
    let timeout = 0;
    const poll = async () => {
      try {
        const current = await fetchDeviceUpdateTask(deviceId);
        if (!disposed) setTask(current);
      } catch { /* Older self-hosted servers do not expose tasks. */ }
      if (!disposed) timeout = window.setTimeout(poll, 3000);
    };
    void poll();
    return () => { disposed = true; window.clearTimeout(timeout); };
  }, [deviceId]);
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

  async function cancelTask(current: DeviceUpdateTask, endWaiting = false) {
    if (!deviceId || current.device_id !== deviceId || taskBusy) return;
    setTaskBusy(true);
    setError("");
    try {
      await cancelDeviceUpdateTask(deviceId, current.id, endWaiting);
      setTask(await fetchDeviceUpdateTask(deviceId));
    } catch (err) {
      setError(err instanceof Error ? serverMessage(err.message) : tr("requestFailed"));
    } finally {
      setTaskBusy(false);
    }
  }

  return (
    <Dialog.Root open onOpenChange={open => { if (!open && !saving) onClose(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/50 backdrop-blur-sm animate-backdrop-enter" />
        <Dialog.Content className="fixed left-1/2 top-1/2 z-50 flex max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-sm flex-col gap-4 overflow-y-auto rounded-xl border border-light-border bg-light-surface p-5 shadow-xl animate-modal-enter [translate:-50%_-50%] dark:border-dark-border dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface [&>*]:shrink-0">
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
              <div className="space-y-2 border-t border-light-border pt-3 text-xs dark:border-dark-border">
                {task && <p aria-live="polite"><UpdateTaskBadge status={task.status} version={task.target_version} /></p>}
                {task?.error_message && <p className="text-error-text dark:text-hud-danger">{task.error_message}</p>}
                <div className="flex flex-wrap items-center gap-2">
                  <Button variant="secondary" size="sm" disabled={taskBusy || saving || changed
                    || Boolean(task && ["downloading", "verifying", "awaiting_confirmation", "installing", "timed_out"].includes(task.status))}
                    onClick={async () => {
                      setTaskBusy(true);
                      setError("");
                      try { setTask(await createDeviceUpdateTask(policy.device_id)); }
                      catch (err) { setError(err instanceof Error ? serverMessage(err.message) : tr("requestFailed")); }
                      finally { setTaskBusy(false); }
                    }}>{tr("updateTaskInstall")}</Button>
                  {task && ["pending", "downloading", "verifying", "awaiting_confirmation"].includes(task.status) && (
                    <Button variant="ghost" size="sm" disabled={taskBusy} onClick={() => {
                      if (task.status === "awaiting_confirmation") setEndWaitingFor(task);
                      else void cancelTask(task);
                    }}>{tr(task.status === "awaiting_confirmation" ? "updateTaskEndWaiting" : "updateTaskCancel")}</Button>
                  )}
                </div>
              </div>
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
      <ConfirmDialog open={endWaitingFor !== null} danger
        title={tr("updateTaskEndWaiting")} description={tr("updateTaskEndWaitingWarning")}
        confirmLabel={tr("updateTaskEndWaiting")} onCancel={() => setEndWaitingFor(null)}
        onConfirm={() => {
          if (endWaitingFor) void cancelTask(endWaitingFor, true);
          setEndWaitingFor(null);
        }} />
    </Dialog.Root>
  );
}
