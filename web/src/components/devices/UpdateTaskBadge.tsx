import { tr } from "../../i18n";
import type { DeviceUpdateTask } from "../../lib/api";
import { Badge } from "../ui";

export function UpdateTaskBadge({ status, version }: {
  status: DeviceUpdateTask["status"];
  version?: string;
}) {
  const tone = status === "succeeded" || status === "satisfied" ? "success"
    : status === "failed" || status === "timed_out" ? "danger"
      : status === "canceled" ? "neutral" : "warning";
  return (
    <Badge tone={tone} className="max-w-full">
      <span className="truncate">{version ? `v${version.replace(/^v/, "")} · ` : ""}{tr(`updateTask_${status}`)}</span>
    </Badge>
  );
}
