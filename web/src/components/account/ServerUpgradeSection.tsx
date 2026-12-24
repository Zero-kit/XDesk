import { useState } from "react";
import { ChevronRight } from "lucide-react";
import { tr } from "../../i18n";
import { GITHUB_REPO } from "../../lib/product";
import { checkForUpdates, openExternalUrl, type UpdateCheckResult } from "../../lib/updater";

const composeCommand = "docker compose pull && docker compose up -d";
const rowClass = "flex w-full items-center gap-1.5 rounded-md px-2 py-1.5 text-left hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle";

export function ServerUpgradeSection({ serverVersion }: { serverVersion: string }) {
  const [copied, setCopied] = useState<boolean | null>(null);
  const [checkingServer, setCheckingServer] = useState(false);
  const [serverResult, setServerResult] = useState<UpdateCheckResult | null>(null);
  const [serverCheckFailed, setServerCheckFailed] = useState(false);
  const sourceUrl = `https://github.com/${GITHUB_REPO}`;

  return (
    <details className="group rounded-md border border-light-border p-2.5 dark:border-dark-border">
      <summary className="flex cursor-pointer select-none list-none items-center justify-between gap-2 text-sm font-medium [&::-webkit-details-marker]:hidden">
        <span>{tr("guideServerUpgrade")} · {serverVersion}</span>
        <ChevronRight aria-hidden="true" className="size-4 shrink-0 text-light-muted-text transition-transform group-open:rotate-90 dark:text-dark-muted-text" />
      </summary>
      <button type="button" className={`${rowClass} mt-2 text-xs`} disabled={checkingServer} onClick={async () => {
        setCheckingServer(true);
        setServerCheckFailed(false);
        setServerResult(null);
        try {
          setServerResult(await checkForUpdates(serverVersion));
        } catch {
          setServerCheckFailed(true);
        } finally {
          setCheckingServer(false);
        }
      }}>{tr(checkingServer ? "checking" : "checkForServerUpdates")}</button>
      {serverCheckFailed && <p role="status" className="px-2 text-xs">{tr("checkFailed")}</p>}
      {serverResult && (serverResult.hasUpdate ? <>
        <button type="button" className={`${rowClass} text-xs`} onClick={() => void openExternalUrl(serverResult.releaseUrl)}>
          v{serverResult.latestVersion} · {tr("guideReleaseNotes")}
        </button>
        {serverResult.notes && <p className="max-h-32 overflow-y-auto whitespace-pre-wrap break-words px-2 text-xs">{serverResult.notes}</p>}
      </> : <p role="status" className="px-2 text-xs">{tr("upToDate")}</p>)}
      <button type="button" className={`${rowClass} mt-2 text-xs`} onClick={() => void openExternalUrl(`${sourceUrl}/releases/latest`)}>
        {tr("guideServerDownload")}
      </button>
      <p className="my-2 text-xs">{tr("guideCopyComposeHelp")}</p>
      <code className="block break-all text-xs">{composeCommand}</code>
      <button type="button" className={`${rowClass} mt-2 text-xs`} onClick={() => {
        if (!navigator.clipboard?.writeText) { setCopied(false); return; }
        void navigator.clipboard.writeText(composeCommand).then(() => setCopied(true), () => setCopied(false));
      }}>{tr("guideCopyCompose")}</button>
      {copied !== null && <p role="status" className="text-xs">{tr(copied ? "copied" : "copyPermissionError")}</p>}
    </details>
  );
}
