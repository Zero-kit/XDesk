import { displayVersion } from "../../lib/semver";
import { useState } from "react";
import { ClipboardCopy, Download, ExternalLink, RefreshCw } from "lucide-react";
import { checkUpgradeHosts, type UpgradeHost, type UpgradeReport } from "../../lib/api";
import { copyText } from "../../lib/copyText";
import { Checkbox, DisclosureRow, SegmentedControl } from "../ui";
import { ReleaseSummary } from "../ReleaseSummary";
import { UpgradeBatches } from "./UpgradeBatches";
import { validateInventory } from "../../lib/upgradeBatches";
import { tr } from "../../i18n";
import { GITHUB_REPO } from "../../lib/product";
import { checkForUpdates, openExternalUrl, type UpdateCheckResult } from "../../lib/updater";

const rowClass = "flex w-full items-center gap-1.5 rounded-md px-2 py-1.5 text-left hover:bg-muted ";
const labels = {
  legacy: "upgradeVersionOld", unknown_version: "upgradeVersionUnknown",
  approval_required: "upgradeApprove", offline: "upgradeOffline", account_access_seen: "upgradeObserved",
  outside_window: "upgradeOutsideWindow",
} as const;

function HostList({ hosts }: { hosts: UpgradeHost[] }) {
  return <ul className="max-h-64 divide-y divide-border overflow-y-auto text-xs">
    {hosts.map(host => <li key={host.id} className="py-2 [overflow-wrap:anywhere]">
      <strong>{host.name || host.id}</strong> · {host.owner} · {host.os} · {host.version || "—"}
      {host.name && <span className="block text-muted-foreground">{host.id}</span>}
      <p>{tr(labels[host.status])}</p>
    </li>)}
  </ul>;
}

function DeploymentSteps({ tag }: { tag: string }) {
  const [deployment, setDeployment] = useState<"git" | "archive" | "image">("git");
  const [prepared, setPrepared] = useState(false);
  const [copied, setCopied] = useState<boolean | null>(null);
  const command = `python3 scripts/xdesk-maintenance.py upgrade ${tag} --source ${deployment} --prepared`;
  return <div className="space-y-2 text-xs">
    <p>{tr("guideCopyComposeHelp")}</p>
    <SegmentedControl ariaLabel={tr("composeMethod")} value={deployment}
      onChange={method => { setDeployment(method); setPrepared(false); setCopied(null); }}
      options={[
        { value: "git", label: tr("composeGit") },
        { value: "archive", label: tr("composeArchive") },
        { value: "image", label: tr("composeImage") },
      ]} />
    <p className="secondary-text">{tr(deployment === "git" ? "composeGitHelp"
      : deployment === "archive" ? "composeArchiveHelp" : "composeImageHelp", tag.slice(1))}</p>
    <p>{tr("upgradeRestoreHelp")}</p>
    <label className="flex cursor-pointer items-start gap-2 py-1">
      <Checkbox aria-label={tr("upgradePrepared")} checked={prepared} onCheckedChange={checked => { setPrepared(checked); setCopied(null); }} />
      {tr("upgradePrepared")}
    </label>
    {prepared && <code className="block break-all rounded-md border border-border bg-muted px-2 py-1.5 font-mono">{command}</code>}
    <button type="button" disabled={!prepared} className={rowClass + "disabled:opacity-50"} onClick={() => {
      void copyText(command).then(() => setCopied(true), () => setCopied(false));
    }}>
      <ClipboardCopy aria-hidden className="size-3.5 shrink-0" />
      {tr("guideCopyCompose")}
    </button>
    {copied !== null && <p role={copied ? "status" : "alert"}>{tr(copied ? "copied" : "copyPermissionError")}</p>}
  </div>;
}

export function ServerUpgradeSection({ serverVersion }: { serverVersion: string }) {
  const label = displayVersion(serverVersion);
  const [busy, setBusy] = useState(false);
  const [release, setRelease] = useState<UpdateCheckResult>();
  const [report, setReport] = useState<UpgradeReport>();
  const [error, setError] = useState<"checkFailed" | "upgradeInspectError">();
  const inspect = async (update?: UpdateCheckResult) => {
    setReport(undefined);
    setError(undefined);
    setBusy(true);
    try {
      const tag = "v" + (update?.hasUpdate ? update.latestVersion : serverVersion.replace(/^v/, ""));
      // A shell command is only available for a canonical, stable release.
      if (update?.hasUpdate && !/^v[0-9]+\.[0-9]+\.[0-9]+$/.test(tag)) throw new Error();
      const result = await checkUpgradeHosts(tag);
      if (!validateInventory(result, tag)) throw new Error();
      setReport(result);
    } catch {
      setError("upgradeInspectError");
    } finally {
      setBusy(false);
    }
  };
  const check = async () => {
    setBusy(true);
    setRelease(undefined);
    setReport(undefined);
    setError(undefined);
    try {
      const result = await checkForUpdates(serverVersion);
      setRelease(result);
      await inspect(result);
    } catch {
      setError("checkFailed");
      setBusy(false);
    }
  };
  const local = report?.hosts.filter(host => host.action === "local_required") ?? [];
  const review = report?.hosts.filter(host => host.action === "review") ?? [];
  const current = report?.hosts.filter(host => host.action === "current") ?? [];
  return (
    <details className="group rounded-md border border-border p-2.5">
      <DisclosureRow className="text-sm font-medium">
        <span>{tr("guideServerUpgrade")}{label && ` · v${label}`}</span>
      </DisclosureRow>
      <button type="button" className={rowClass + "mt-2 text-xs"} disabled={busy} onClick={() => void check()}>
        <RefreshCw aria-hidden className={`size-3.5 shrink-0 ${busy ? "motion-safe:animate-spin" : ""}`} />
        {tr(busy ? "checking" : "checkForServerUpdates")}
      </button>
      {release && (release.hasUpdate ? <>
        <button type="button" className={rowClass + "text-xs"} onClick={() => void openExternalUrl(release.releaseUrl)}>
          <ExternalLink aria-hidden className="size-3.5 shrink-0" />
          v{release.latestVersion} · {tr("guideReleaseNotes")}
        </button>
        <ReleaseSummary notes={release.notes} className="my-2 max-h-48 overflow-y-auto rounded-lg bg-muted/50 p-3" />
      </> : <p role="status" className="px-2 text-xs">{tr("noNewStableServer")}</p>)}
      <button type="button" disabled={busy} className={rowClass + "text-xs"} onClick={() => void inspect(release)}>
        {tr("upgradeHostsCheck")}
      </button>
      {error && <p role="alert" className="px-2 text-xs text-error-text">{tr(error)}</p>}
      {report && <div className="mx-2 space-y-3 text-xs">
        <p>{tr("upgradeHostSummary", report.hosts.length, report.disabled)}</p>
        <p>{tr("upgradeWindow", report.minimum_host, report.maximum_target, report.target)}</p>
        {!report.target_in_window && <p role="alert" className="text-warning-text">{tr("upgradeTargetUnknown", report.target)}</p>}
        {report.at_risk > 0 && <div className="rounded-md border border-warning-border bg-warning-surface p-3">
          <strong role="alert" className="text-warning-text">{tr("upgradeRisk", report.at_risk)}</strong>
          <p className="my-1">{tr("upgradeRiskSteps")}</p>
          {local.length > 0 && <><p className="font-medium">{tr("upgradeLocalGroup", local.length)}</p><HostList hosts={local} /></>}
          {review.length > 0 && <><p className="font-medium">{tr("upgradeReviewGroup", review.length)}</p><HostList hosts={review} /></>}
        </div>}
        {current.length > 0 && <details>
          <summary className="cursor-pointer">{tr("upgradeConfirmedList", current.length)}</summary>
          <HostList hosts={current} />
        </details>}
        {report.target_in_window && (report.hosts.some(host => host.action === "candidate")
          ? <UpgradeBatches report={report} onComplete={latest => setReport(previous => previous === report ? latest : previous)} />
          : release?.hasUpdate ? <DeploymentSteps tag={report.target} /> : !release && <p>{tr("upgradeShellHelp")}</p>)}
      </div>}
      <button type="button" className={rowClass + "mt-2 text-xs"} onClick={() => void openExternalUrl(
        release?.hasUpdate ? release.releaseUrl : `https://github.com/${GITHUB_REPO}/releases`)}>
        <Download aria-hidden className="size-3.5 shrink-0" />
        {tr("guideServerDownload")}
      </button>
    </details>
  );
}
