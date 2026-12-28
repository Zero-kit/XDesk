import type { DeviceUpdatePolicy, DeviceUpdateTask } from "../../lib/api.ts";
import { compareSemver } from "../../lib/semver.ts";

// Creating a task supersedes any pending task on the server. Quick actions
// and batches must leave those tasks, running installers and timeouts alone.
export function canScheduleUpdate(status?: string) {
  return !status || ["succeeded", "satisfied", "failed", "canceled"].includes(status);
}

export function isFinishedUpdate(status?: string) {
  return status === "succeeded" || status === "satisfied" || status === "canceled";
}

export interface UpdateRetryReview {
  taskId: string;
  revision: number;
  epoch: string;
  version: string;
  buildCode: number;
  satisfied: boolean;
}

export function reviewTimedOutUpdate(
  policy: DeviceUpdatePolicy, taskId: string, current: DeviceUpdateTask | null, report?: DeviceUpdatePolicy,
): UpdateRetryReview | null {
  if (!current || current.id !== taskId || current.status !== "timed_out" || current.device_id !== policy.device_id ||
      !report || report.device_id !== policy.device_id || report.latest_update_task_status !== "timed_out" ||
      report.update_policy_epoch !== policy.update_policy_epoch || report.update_channel_rev !== policy.update_channel_rev ||
      report.effective_update_channel !== policy.effective_update_channel ||
      report.reported_update_channel_rev !== report.update_channel_rev ||
      report.reported_update_channel !== report.effective_update_channel ||
      !report.reported_update_version?.trim() || !current.target_version?.trim() ||
      (current.target_build_code > 0 && !(report.reported_build_code > 0))) return null;
  return {
    taskId, revision: report.update_channel_rev, epoch: report.update_policy_epoch,
    version: report.reported_update_version, buildCode: report.reported_build_code,
    satisfied: compareSemver(report.reported_update_version, current.target_version) >= 0 &&
      report.reported_build_code >= current.target_build_code,
  };
}
