import { tr } from "../i18n";
import type { UpdateProgress } from "../lib/updater";
import { ProgressBar } from "./ui";

export function UpdateDownload({ progress }: { progress: UpdateProgress | null }) {
  const done = progress?.stage === "verifying" || progress?.stage === "installing";
  const value = done ? 100 : progress && progress.total > 0 ? progress.downloaded * 100 / progress.total : null;
  return (
    <div className="flex flex-col gap-1">
      <ProgressBar label={tr("downloadBusy")} value={value} />
      {progress && progress.downloaded > 0 && (
        <span className="font-mono text-[10px] text-muted-foreground tabular-nums text-right">
          {(progress.downloaded / 1048576).toFixed(1)}
          {progress.total > 0 ? " / " + (progress.total / 1048576).toFixed(1) + " MB" : " MB"}
        </span>
      )}
    </div>
  );
}
