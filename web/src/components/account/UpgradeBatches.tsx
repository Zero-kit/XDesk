import { useState } from "react";
import { tr } from "../../i18n";
import { checkUpgradeHosts, type UpgradeReport } from "../../lib/api";
import { copyText } from "../../lib/copyText";
import { planBatches, verifyBatch } from "../../lib/upgradeBatches";
import { Button, Checkbox, Select } from "../ui";

// This panel coordinates the people who own the hosts. It never creates an
// installation task or grants an administrator control of another account.
export function UpgradeBatches({ report, onComplete }: {
  report: UpgradeReport;
  onComplete: (latest: UpgradeReport) => void;
}) {
  const [pilot, setPilot] = useState("");
  const [index, setIndex] = useState(0);
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState<boolean>();
  const [error, setError] = useState("");
  const batches = planBatches(report.hosts, pilot.slice(1));
  const batch = batches[index];
  const candidates = report.hosts.filter(h => h.action === "candidate");
  const copy = async () => {
    setBusy(true);
    try {
      await copyText(JSON.stringify({
        target: report.target, batch: index + 1, total: batches.length,
        owner: batch[0].owner,
        hosts: batch.map(({ id, name, os, version }) => ({ id, name, os, version })),
        instructions: tr("upgradeBatchSteps", report.target),
      }, null, 2));
      setCopied(true);
    } catch {
      setCopied(false);
    } finally {
      setBusy(false);
    }
  };
  const verify = async () => {
    setBusy(true);
    setError("");
    setCopied(undefined);
    setConfirmed(false);
    try {
      const latest = await checkUpgradeHosts(report.target);
      const remaining = verifyBatch(report, latest, batches.slice(0, index + 1).flat());
      if (remaining === "changed") setError(tr("upgradeBatchChanged"));
      else if (remaining.length) setError(tr("upgradeBatchWaiting", report.target, remaining.join(", ")));
      else if (index + 1 === batches.length) onComplete(latest);
      else setIndex(index + 1);
    } catch {
      setError(tr("upgradeInspectError"));
    } finally {
      setBusy(false);
    }
  };
  return <div className="space-y-2 rounded-md border border-border p-3">
    <strong>{tr("upgradeBatchTitle", candidates.length)}</strong>
    <p>{tr("upgradeBatchPlan")}</p>
    {index === 0 && <Select size="sm" aria-label={tr("upgradePilot")} placeholder={tr("upgradePilot")}
      value={pilot} className="w-full" disabled={busy}
      onValueChange={id => { setPilot(id); setConfirmed(false); setError(""); setCopied(undefined); }}
      options={[{ value: "", label: tr("upgradePilot") }, ...candidates.map(host =>
        ({ value: "#" + host.id, label: [host.name, host.owner, host.id].filter(Boolean).join(" · ") }))]} />}
    {batch && <>
      <p className="font-medium [overflow-wrap:anywhere]" role="status">{tr("upgradeBatchNumber", index + 1, batches.length, batch[0].owner)}</p>
      <ul className="divide-y divide-border [overflow-wrap:anywhere]">
        {batch.map(h => <li className="py-1" key={h.id}>{h.name} · {h.id} · {h.os} · {h.version} → {report.target}</li>)}
      </ul>
      <p>{tr("upgradeBatchSteps", report.target)}</p>
      <Button size="sm" variant="secondary" disabled={busy} onClick={() => void copy()}>{tr("upgradeBatchCopy")}</Button>
      {copied !== undefined && <p role="status">{tr(copied ? "copied" : "copyPermissionError")}</p>}
      <label className="flex cursor-pointer items-start gap-2 py-1">
        <Checkbox aria-label={tr("upgradeBatchVerified")} checked={confirmed} disabled={busy} onCheckedChange={setConfirmed} />
        {tr("upgradeBatchVerified")}
      </label>
      <Button size="sm" disabled={!confirmed || busy} onClick={() => void verify()}>{tr("upgradeBatchVerify")}</Button>
      {error && <p role="alert" className="text-error-text [overflow-wrap:anywhere]">{error}</p>}
    </>}
  </div>;
}
