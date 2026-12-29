import * as Dialog from "@radix-ui/react-dialog";
import { DeviceDialogContent, deviceVersionLabel } from "./DeviceDialog";
import { useContext, useEffect, useState } from "react";
import { UpdatePolicyContext } from "../../hooks/useUpdatePolicies";
import { tr } from "../../i18n/index.ts";
import { serverMessage } from "../../i18n/errors.ts";
import { cancelDeviceUpdateTask, createDeviceUpdateTask, fetchDeviceUpdateTask, fetchUpdatePolicies, getStoredToken, saveDeviceUpdatePolicy, type DeviceUpdatePolicy, type DeviceUpdateTask } from "../../lib/api";
import { getServerBaseUrl } from "../../lib/platform";
import { canScheduleUpdate, isFinishedUpdate, reviewTimedOutUpdate, type UpdateRetryReview } from "./updateTaskActions";
import { UpdateTaskBadge } from "./UpdateTaskBadge";
import { useSubmitLock } from "../../hooks/useSubmitLock";
import { Button, ConfirmDialog, InlineFeedback, SegmentedControl, Switch } from "../ui";

function RetryVersionComparison({ review, task }: { review: UpdateRetryReview; task: DeviceUpdateTask }) {
  const reported = deviceVersionLabel(review.version);
  const previous = deviceVersionLabel(task.target_version);
  const compareBuilds = reported === previous && review.buildCode > 0 && task.target_build_code > 0;
  const showBuildNumbers = !compareBuilds && (review.buildCode > 0 || task.target_build_code > 0);
  const cells = [
    [tr(compareBuilds ? "updateTaskReportedBuild" : "updateTaskReportedVersion"), reported, review.buildCode],
    [tr(compareBuilds ? "updateTaskPreviousBuild" : "updateTaskPreviousTarget"), previous, task.target_build_code],
  ] as const;
  return (
    <div aria-live="polite" className="space-y-2 leading-relaxed [overflow-wrap:anywhere]">
      <div className="select-text overflow-hidden rounded-lg border border-border tabular-nums">
        {compareBuilds && <p className="border-b border-border bg-muted/50 px-3 py-2 text-sm font-medium">{reported}</p>}
        <dl className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,8rem),1fr))] gap-px bg-border">
          {cells.map(([label, version, code]) => (
            <div key={label} className={`grid min-w-0 grid-rows-subgrid gap-y-0 bg-muted px-3 py-2 ${showBuildNumbers ? "row-span-3" : "row-span-2"}`}>
              <dt className="text-muted-foreground">{label}</dt>
              <dd className="mt-1 text-sm font-medium">{compareBuilds ? code : version}</dd>
              {!compareBuilds && code > 0 && <dd className="text-muted-foreground">{tr("updateTaskBuildNumber", code)}</dd>}
            </div>
          ))}
        </dl>
      </div>
      {review.satisfied && <p className="font-medium text-emerald-text">{tr("updateTaskTargetMet")}</p>}
      <p className="text-muted-foreground">{tr("updateTaskReviewVersion")}</p>
    </div>
  );
}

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
  const [task, setTask] = useState<DeviceUpdateTask | null>();
  const action = useSubmitLock();
  const taskBusy = action.pending && !saving;
  const [endWaitingFor, setEndWaitingFor] = useState<DeviceUpdateTask | null>(null);
  const [confirmRetry, setConfirmRetry] = useState<string | null>(null);
  const [review, setReview] = useState<UpdateRetryReview | null>(null);
  const deviceId = policy?.device_id;
  const taskStatus = task === undefined ? policy?.latest_update_task_status : task?.status;
  const finished = isFinishedUpdate(taskStatus);
  const timedOut = taskStatus === "timed_out";
  const taskFailed = taskStatus === "failed" || timedOut;
  const reviewed = timedOut && review && review.taskId === task?.id &&
    review.epoch === policy?.update_policy_epoch && review.revision === policy.update_channel_rev ? review : null;
  useEffect(() => {
    if (!deviceId || action.pending) return;
    let disposed = false;
    let timeout = 0;
    let inFlight = false;
    let refreshRequested = false;
    const poll = async () => {
      if (disposed) return;
      if (inFlight) {
        refreshRequested = true;
        return;
      }
      inFlight = true;
      window.clearTimeout(timeout);
      try {
        const current = await fetchDeviceUpdateTask(deviceId);
        if (!disposed && (!current || current.device_id === deviceId)) {
          setTask(current);
          setConfirmRetry(previous => current?.status === "timed_out" && previous === current.id ? previous : null);
          setEndWaitingFor(previous => current?.status === "awaiting_confirmation" && previous?.id === current.id ? previous : null);
        }
      } catch { /* Retry at the next poll. Actions separately recheck the task. */ }
      inFlight = false;
      if (disposed) return;
      const delay = refreshRequested ? 0 : 3000;
      refreshRequested = false;
      timeout = window.setTimeout(poll, delay);
    };
    const onTaskChanged = () => { void poll(); };
    window.addEventListener("xdesk:update-task", onTaskChanged);
    void poll();
    return () => {
      disposed = true;
      window.clearTimeout(timeout);
      window.removeEventListener("xdesk:update-task", onTaskChanged);
    };
  }, [deviceId, action.pending]);
  const status = !policy || policy.reported_update_channel_rev === null ? "updatePolicyUnreported"
    : policy.reported_update_channel_rev < policy.update_channel_rev ? "updatePolicyPending"
    : policy.reported_update_channel === policy.effective_update_channel ? "updatePolicyApplied" : "updatePolicyModified";

  const changed = !!policy && (channel !== policy.update_channel || locked !== policy.update_channel_locked);
  const canSave = changed || status === "updatePolicyModified";
  const accountDefault = policies?.snapshot?.account_update_channel;
  const statusClass = status === "updatePolicyApplied"
    ? "bg-emerald-surface text-emerald-text"
    : status === "updatePolicyPending"
      ? "bg-warning/15 text-warning-text"
      : "bg-card  text-muted-foreground ";

  function save() {
    if (!policy || !canSave || saving || taskBusy) return;
    return action.run(async signal => {
      setSaving(true);
      setError("");
      try {
        await saveDeviceUpdatePolicy(policy.device_id, channel, locked);
        if (signal.aborted) return;
        await policies?.refresh();
        if (!signal.aborted) onClose();
      } catch (err) {
        if (!signal.aborted) setError(err instanceof Error ? err.message : tr("requestFailed"));
      } finally {
        if (!signal.aborted) setSaving(false);
      }
    });
  }

  // The first request after confirming installer exit is read-only. Recheck
  // both the task and the reported version before the separate schedule click.
  function scheduleOrReview(retryId?: string) {
    if (!deviceId || !policy || taskBusy || saving || changed) return;
    return action.run(async signal => {
      const token = getStoredToken();
      const server = getServerBaseUrl();
      const currentSession = () => !signal.aborted && token === getStoredToken() && server === getServerBaseUrl();
      setError("");
      try {
        const [current, snapshot] = await Promise.all([
          fetchDeviceUpdateTask(deviceId), retryId ? fetchUpdatePolicies() : undefined,
        ]);
        if (!currentSession()) return;
        if (!current || current.device_id === deviceId) setTask(current);
        if (retryId) {
          const report = snapshot?.devices.find(d => d.device_id === deviceId);
          const next = reviewTimedOutUpdate(policy, retryId, current, report);
          setReview(next);
          if (!next) {
            setError(tr("updateTaskReviewRequired"));
            void policies?.refresh();
            return;
          }
          if (!reviewed || reviewed.version !== next.version || reviewed.buildCode !== next.buildCode) return;
        } else if (current && (current.device_id !== deviceId || !canScheduleUpdate(current.status))) {
          setError(tr("updateTaskReviewRequired"));
          return;
        }
        const nextTask = await createDeviceUpdateTask(deviceId);
        if (!currentSession()) return;
        setTask(nextTask);
        setReview(null);
        void policies?.refresh();
      } catch (err) {
        if (!currentSession()) return;
        setReview(null);
        setError(err instanceof Error ? serverMessage(err.message) : tr("requestFailed"));
      }
    });
  }

  function cancelTask(current: DeviceUpdateTask, endWaiting = false) {
    if (!deviceId || current.device_id !== deviceId || current.id !== task?.id || taskBusy || saving) return;
    return action.run(async signal => {
      setError("");
      try {
        await cancelDeviceUpdateTask(deviceId, current.id, endWaiting);
        if (signal.aborted) return;
        setTask({ ...current, status: "canceled" });
        void policies?.refresh();
      } catch (err) {
        if (!signal.aborted) setError(err instanceof Error ? serverMessage(err.message) : tr("requestFailed"));
      }
    });
  }

  return (
    <Dialog.Root open onOpenChange={open => { if (!open && !saving && !taskBusy) onClose(); }}>
      <DeviceDialogContent title={tr("updateChannel")} actions={policy ? (
        <>
          <Button variant="secondary" onClick={onClose} disabled={saving || taskBusy}>{tr("cancel")}</Button>
          <Button variant="primary" onClick={() => void save()} disabled={saving || taskBusy || !canSave}>
            {tr(changed || status !== "updatePolicyModified" ? "save" : "resendUpdatePolicy")}
          </Button>
        </>
      ) : (
        <Button variant="secondary" onClick={onClose}>{tr("close")}</Button>
      )}>
        <Dialog.Description asChild>
          {policy ? (
            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-md bg-muted p-3">
                <div className="min-w-0">
                  <div className="break-words text-sm font-medium">{name}</div>
                  {!reviewed && <div className="break-all font-mono text-xs text-muted-foreground">
                    {deviceVersionLabel(policy.reported_update_version || version)}
                  </div>}
                </div>
                <span className={`rounded-full px-2 py-1 text-xs ${statusClass}`}>{tr(status)}</span>
              </div>
              <p className="text-xs text-muted-foreground">
                {policy.reported_update_channel
                  ? tr("deviceReportedChannel", tr(policy.reported_update_channel === "preview" ? "previewChannel" : "stableChannel"))
                  : tr("remoteUpdateChannelUnknown")}
              </p>
            </div>
          ) : (
            <InlineFeedback tone={policies?.loadError || policies?.snapshot ? "error" : "info"} className="text-sm">
              {unavailableReason}
            </InlineFeedback>
          )}
        </Dialog.Description>
        {policy && (
          <>
            <SegmentedControl ariaLabel={tr("updateChannel")} value={channel}
              onChange={value => { setChannel(value); if (!value) setLocked(false); }}
              options={[
                { value: "", label: tr("followAccountChannel"), disabled: saving || taskBusy },
                { value: "stable", label: tr("stableChannel"), disabled: saving || taskBusy },
                { value: "preview", label: tr("previewChannel"), disabled: saving || taskBusy },
              ]} />
            {!channel && accountDefault && (
              <p className="text-xs text-muted-foreground">
                {tr("accountDefaultChannelPreview", tr(accountDefault === "preview" ? "previewChannel" : "stableChannel"))}
              </p>
            )}
            {channel && <label className="flex items-center justify-between gap-2 text-sm">
              {tr("lockUpdateChannel")}
              <Switch checked={locked} disabled={saving || taskBusy} onChange={setLocked} label={tr("lockUpdateChannel")} />
            </label>}
            <div className="space-y-2 border-t border-border pt-3 text-xs">
              {taskStatus && (
                <InlineFeedback tone={taskFailed ? "error" : "info"}>
                  {finished && <span className="mb-1 block text-muted-foreground">{tr("updateTaskPrevious")}</span>}
                  <UpdateTaskBadge status={taskStatus} version={reviewed ? undefined : task?.target_version ?? policy.latest_update_task_version} />
                  {taskFailed && task?.error_message && <span className="mt-2 block">{serverMessage(task.error_message)}</span>}
                </InlineFeedback>
              )}
              {reviewed && task && <RetryVersionComparison review={reviewed} task={task} />}
              <div className="flex flex-wrap items-center gap-2">
                <Button variant="secondary" size="sm" disabled={taskBusy || saving || changed
                  || (timedOut ? !task : !canScheduleUpdate(taskStatus))}
                  onClick={() => {
                    if (timedOut && !reviewed && task) setConfirmRetry(task.id);
                    else void scheduleOrReview(reviewed?.taskId);
                  }}>{tr(timedOut && !reviewed ? "updateTaskRetry" : "updateTaskInstall")}</Button>
                {task && ["pending", "downloading", "verifying", "awaiting_confirmation"].includes(task.status) && (
                  <Button variant="ghost" size="sm" disabled={taskBusy || saving} onClick={() => {
                    if (task.status === "awaiting_confirmation") setEndWaitingFor(task);
                    else void cancelTask(task);
                  }}>{tr(task.status === "awaiting_confirmation" ? "updateTaskEndWaiting" : "updateTaskCancel")}</Button>
                )}
              </div>
            </div>
            {error && <InlineFeedback tone="error" className="text-xs">{error}</InlineFeedback>}
          </>
        )}
      </DeviceDialogContent>
      <ConfirmDialog open={confirmRetry !== null && confirmRetry === task?.id}
        title={tr("updateTaskRetry")} description={tr("updateTaskConfirmExit", name)}
        confirmLabel={tr("updateTaskRefreshVersion")} onCancel={() => setConfirmRetry(null)}
        onConfirm={() => {
          if (confirmRetry) void scheduleOrReview(confirmRetry);
          setConfirmRetry(null);
        }} />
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
