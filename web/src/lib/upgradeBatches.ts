import type { UpgradeHost, UpgradeReport } from "./api.ts";
import { compareSemver } from "./semver.ts";

// The target server declares its window. Fail closed on a partial or stale
// response, including older servers that only reported online presence.
export function validateInventory(report: UpgradeReport, tag: string): boolean {
  if (!report || report.target !== tag || !Array.isArray(report.hosts) ||
      !Number.isSafeInteger(report.disabled) || report.disabled < 0 ||
      typeof report.target_in_window !== "boolean" ||
      !(compareSemver(report.minimum_host, report.maximum_target) <= 0) ||
      report.target_in_window !== (compareSemver(tag, report.minimum_host) >= 0 &&
        compareSemver(tag, report.maximum_target) <= 0)) return false;
  const ids = new Set<string>();
  let risks = 0;
  for (const h of report.hosts) {
    if (!h || typeof h.id !== "string" || !h.id || ids.has(h.id) || typeof h.name !== "string" ||
        typeof h.owner !== "string" || !h.owner || typeof h.version !== "string" || typeof h.os !== "string" ||
        typeof h.online !== "boolean" || typeof h.has_grant !== "boolean") return false;
    ids.add(h.id);
    switch (h.action) {
      case "local_required":
        if (!["legacy", "approval_required", "unknown_version"].includes(h.status)) return false;
        risks++;
        break;
      case "review":
        if (!h.has_grant || !["unknown_version", "offline", "outside_window"].includes(h.status)) return false;
        risks++;
        break;
      case "candidate": case "current": {
        const version = "v" + h.version.trim().replace(/^v/, "");
        if (!report.target_in_window || !h.online || !h.has_grant || h.status !== "account_access_seen" ||
            !(compareSemver(version, report.minimum_host) >= 0) ||
            !(h.action === "current" ? version === tag : compareSemver(version, tag) < 0)) return false;
        break;
      }
      default: return false;
    }
  }
  return risks === report.at_risk;
}

// First try one explicitly selected host with independent recovery. Never put
// different owners' host inventories in the same handoff.
export function planBatches(hosts: UpgradeHost[], pilot: string): UpgradeHost[][] {
  const candidates = hosts.filter(host => host.action === "candidate");
  const first = candidates.find(host => host.id === pilot);
  if (!first) return [];
  const batches = [[first]];
  const byOwner = new Map<string, UpgradeHost[]>();
  for (const host of candidates) {
    if (host.id === pilot) continue;
    let group = byOwner.get(host.owner);
    if (!group || group.length === 3) {
      group = [];
      byOwner.set(host.owner, group);
      batches.push(group);
    }
    group.push(host);
  }
  return batches;
}

export function verifyBatch(before: UpgradeReport, after: UpgradeReport, required: UpgradeHost[]) {
  if (!validateInventory(after, before.target) || !after.target_in_window ||
      before.maximum_target !== after.maximum_target || before.minimum_host !== after.minimum_host ||
      before.disabled !== after.disabled || before.hosts.length !== after.hosts.length) return "changed";
  const latest = new Map(after.hosts.map(h => [h.id, h]));
  const expected = new Set(required.map(h => h.id));
  const waiting: string[] = [];
  for (const host of before.hosts) {
    const fresh = latest.get(host.id);
    if (!fresh || fresh.owner !== host.owner || fresh.os !== host.os) return "changed";
    if (expected.has(host.id)) {
      if (fresh.action !== "current") waiting.push(host.id);
    } else if (fresh.action !== host.action || fresh.status !== host.status || fresh.version !== host.version) {
      return "changed";
    }
  }
  return waiting;
}
