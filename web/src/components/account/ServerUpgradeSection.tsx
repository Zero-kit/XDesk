import { DisclosureRow } from "../ui";
import { useState } from "react";
import { ClipboardCopy, Download, ExternalLink, RefreshCw } from "lucide-react";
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
      <DisclosureRow className="text-sm font-medium">
        <span>{tr("guideServerUpgrade")} · {serverVersion}</span>
      </DisclosureRow>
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
      }}>
        <RefreshCw aria-hidden className={`size-3.5 shrink-0 ${checkingServer ? "motion-safe:animate-spin" : ""}`} />
        {tr(checkingServer ? "checking" : "checkForServerUpdates")}
      </button>
      {serverCheckFailed && <p role="alert" className="px-2 text-xs text-error-text dark:text-hud-danger">{tr("checkFailed")}</p>}
      {serverResult && (serverResult.hasUpdate ? <>
        <button type="button" className={`${rowClass} text-xs`} onClick={() => void openExternalUrl(serverResult.releaseUrl)}>
          <ExternalLink aria-hidden className="size-3.5 shrink-0" />
          v{serverResult.latestVersion} · {tr("guideReleaseNotes")}
        </button>
        {serverResult.notes && <p className="max-h-32 overflow-y-auto whitespace-pre-wrap break-words px-2 text-xs">{serverResult.notes}</p>}
      </> : <p role="status" className="px-2 text-xs text-emerald-text dark:text-online">{tr("upToDate")}</p>)}
      <button type="button" className={`${rowClass} mt-2 text-xs`} onClick={() => void openExternalUrl(`${sourceUrl}/releases/latest`)}>
        <Download aria-hidden className="size-3.5 shrink-0" />
        {tr("guideServerDownload")}
      </button>
      <p className="my-2 text-xs text-light-muted-text dark:text-dark-muted-text">{tr("guideCopyComposeHelp")}</p>
      <code className="block break-all rounded-md border border-light-border bg-light-surface-subtle px-2 py-1.5 font-mono text-xs dark:border-dark-border dark:bg-dark-surface-subtle">{composeCommand}</code>
      <button type="button" className={`${rowClass} mt-2 text-xs`} onClick={() => {
        if (!navigator.clipboard?.writeText) { setCopied(false); return; }
        void navigator.clipboard.writeText(composeCommand).then(() => setCopied(true), () => setCopied(false));
      }}>
        <ClipboardCopy aria-hidden className="size-3.5 shrink-0" />
        {tr("guideCopyCompose")}
      </button>
      {copied !== null && <p role={copied ? "status" : "alert"} className={copied ? "text-xs text-emerald-text dark:text-online" : "text-xs text-error-text dark:text-hud-danger"}>{tr(copied ? "copied" : "copyPermissionError")}</p>}
    </details>
  );
}
