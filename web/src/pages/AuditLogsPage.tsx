import { tr, locale } from "../i18n/index.ts";
import { useEffect, useMemo, useState } from "react";
import {
  ArrowRight,
  ChevronRight,
  ClipboardList,
  Download,
  KeyRound,
  LogIn,
  LogOut,
  Monitor,
  Terminal,
  Pencil,
  PhoneOff,
  Power,
  RefreshCw,
  RotateCw,
  Search,
  ShieldAlert,
  Trash2,
} from "lucide-react";
import { AuditLog, listAuditLogs } from "../lib/api";
import { Button, Input, Select } from "../components/ui";

type AuditFilter = "all" | "session" | "device" | "auth";
type TimeRange = "all" | "24h" | "7d" | "30d";

const ACTION_META: Record<
  string,
  { label: string; category: Exclude<AuditFilter, "all">; badgeCls: string; icon: JSX.Element }
> = {
  "session.tool": {
    get label() { return tr("remoteTools"); },
    category: "session",
    badgeCls:
      "bg-light-surface-subtle border-light-border text-light-muted-text dark:bg-dark-surface-subtle dark:border-dark-border dark:text-dark-muted-text",
    icon: <Terminal className="w-3.5 h-3.5" />,
  },
  "session.connect": {
    get label() { return tr("remoteConnection"); },
    category: "session",
    badgeCls:
      "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online",
    icon: <Monitor className="w-3.5 h-3.5" />,
  },
  "session.disconnect": {
    get label() { return tr("disconnectLabel"); },
    category: "session",
    badgeCls:
      "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text",
    icon: <PhoneOff className="w-3.5 h-3.5" />,
  },
  "auth.login": {
    get label() { return tr("signIn"); },
    category: "auth",
    badgeCls:
      "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface",
    icon: <LogIn className="w-3.5 h-3.5" />,
  },
  "auth.login_failed": {
    get label() { return tr("signInFailed"); },
    category: "auth",
    badgeCls:
      "bg-error-surface border-error-border text-error-text dark:bg-hud-danger-bg dark:border-hud-danger/30 dark:text-hud-danger",
    icon: <ShieldAlert className="w-3.5 h-3.5" />,
  },
  "auth.password": {
    get label() { return tr("changePasswordLabel"); },
    category: "auth",
    badgeCls:
      "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface",
    icon: <KeyRound className="w-3.5 h-3.5" />,
  },
  "auth.session_revoke": {
    get label() { return tr("revokeSession"); },
    category: "auth",
    badgeCls: "bg-warning/15 border-warning/30 text-warning-text dark:text-warning",
    icon: <LogOut className="w-3.5 h-3.5" />,
  },
  "device.wake": {
    get label() { return tr("remoteWake"); },
    category: "device",
    badgeCls:
      "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online",
    icon: <Power className="w-3.5 h-3.5" />,
  },
  "device.update": {
    get label() { return tr("updateDevice"); },
    category: "device",
    badgeCls:
      "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text",
    icon: <Pencil className="w-3.5 h-3.5" />,
  },
  "device.update_agent": {
    get label() { return tr("remoteUpdate"); },
    category: "device",
    badgeCls:
      "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online",
    icon: <Download className="w-3.5 h-3.5" />,
  },
  "device.reboot": {
    get label() { return tr("remoteRestart"); },
    category: "device",
    badgeCls: "bg-warning/15 border-warning/30 text-warning-text dark:text-warning",
    icon: <RotateCw className="w-3.5 h-3.5" />,
  },
  "device.shutdown": {
    get label() { return tr("remoteShutdown"); },
    category: "device",
    badgeCls:
      "bg-error-surface border-error-border text-error-text dark:bg-hud-danger-bg dark:border-hud-danger/30 dark:text-hud-danger",
    icon: <Power className="w-3.5 h-3.5" />,
  },
  "device.delete": {
    get label() { return tr("removeDevice"); },
    category: "device",
    badgeCls:
      "bg-error-surface border-error-border text-error-text dark:bg-hud-danger-bg dark:border-hud-danger/30 dark:text-hud-danger",
    icon: <Trash2 className="w-3.5 h-3.5" />,
  },
};

function formatTime(unixSec: number) {
  if (!unixSec) return "—";
  const d = new Date(unixSec * 1000);
  return d.toLocaleString(locale(), {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}

export function AuditLogsPage() {
  const language = locale();
  const [logs, setLogs] = useState<AuditLog[]>([]);
  const [loading, setLoading] = useState(true);
  const [filter, setFilter] = useState<AuditFilter>("all");
  const [timeRange, setTimeRange] = useState<TimeRange>("all");
  const [query, setQuery] = useState("");

  const [more, setMore] = useState(false);
  const [device, setDevice] = useState("");
  const [loadError, setLoadError] = useState(false);
  const load = async (append = false) => {
    setLoadError(false);
    setLoading(true);
    try {
      const res = await listAuditLogs(append ? logs.at(-1) : undefined);
      if (!append) setDevice("");
      setLogs(append ? [...logs, ...res.logs] : res.logs);
      setMore(!!res.more);
    } catch {
      setLoadError(true);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, [language]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    const nowSec = Math.floor(Date.now() / 1000);
    const rangeSec =
      timeRange === "24h" ? 86400 : timeRange === "7d" ? 7 * 86400 : timeRange === "30d" ? 30 * 86400 : 0;
    return logs.filter((item) => {
      if (device && item.device_id !== device) return false;
      if (rangeSec > 0 && item.created_at < nowSec - rangeSec) return false;
      const meta = ACTION_META[item.action];
      if (filter !== "all") {
        const cat =
          meta?.category ??
          (item.action.startsWith("auth.") ? "auth" : item.action.startsWith("session.") ? "session" : "device");
        if (cat !== filter) return false;
      }
      if (!q) return true;
      const label = meta?.label || item.action;
      return (
        label.toLowerCase().includes(q) ||
        (item.source_device || "").toLowerCase().includes(q) ||
        (item.device_name || "").toLowerCase().includes(q) ||
        (item.detail || "").toLowerCase().includes(q) ||
        (item.remote_ip || "").toLowerCase().includes(q)
      );
    });
  }, [logs, filter, timeRange, query, device, language]);

  const exportCSV = () => {
    const esc = (v: string) => `"${(v || "").replace(/"/g, '""')}"`;
    const header = [tr("time"), tr("eventType"), tr("sourceDevice"), tr("targetDevice"), tr("details"), tr("remoteIp")].join(",");
    const rows = filtered.map((item) => {
      const label = ACTION_META[item.action]?.label || item.action;
      const ts = item.created_at ? new Date(item.created_at * 1000).toLocaleString(locale()) : "";
      return [
        esc(ts),
        esc(label),
        esc(item.source_device || ""),
        esc(item.device_name || ""),
        esc(item.detail || ""),
        esc(item.remote_ip || ""),
      ].join(",");
    });
    const csv = "\uFEFF" + [header, ...rows].join("\r\n");
    const blob = new Blob([csv], { type: "text/csv;charset=utf-8;" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `xdesk-audit-${new Date().toISOString().slice(0, 10)}.csv`;
    a.click();
    URL.revokeObjectURL(url);
  };

  return (
    <div className="flex flex-col gap-5">
      {/* Filter & Search Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div
          role="group"
          aria-label={tr("filterByEventType")}
          className="grid w-full grid-cols-2 sm:inline-flex sm:w-auto items-stretch p-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border"
        >
          {(
            [
              { id: "all", label: tr("all") },
              { id: "session", label: tr("remoteConnection") },
              { id: "device", label: tr("deviceManagement") },
              { id: "auth", label: tr("accountSecurityLabel") },
            ] as const
          ).map((tab) => {
            const active = filter === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => setFilter(tab.id)}
                className={`px-1.5 sm:px-3 py-1 rounded-sm text-[12px] font-medium transition-colors ${
                  active
                    ? "bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface shadow-sm"
                    : "text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface"
                }`}
              >
                {tab.label}
              </button>
            );
          })}
        </div>

        <div className="flex min-w-0 w-full flex-wrap items-center gap-2 sm:w-auto justify-end">
          <div
            role="group"
            aria-label={tr("timeRange")}
            className="inline-flex items-center p-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border"
          >
            {(
              [
                { id: "all", label: tr("all") },
                { id: "24h", label: "24h" },
                { id: "7d", label: tr("label7Days") },
                { id: "30d", label: tr("label30Days") },
              ] as const
            ).map((r) => (
              <button
                key={r.id}
                type="button"
                onClick={() => setTimeRange(r.id)}
                className={`px-2 py-1 rounded-sm text-[11px] font-medium transition-colors ${
                  timeRange === r.id
                    ? "bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface shadow-sm"
                    : "text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface"
                }`}
              >
                {r.label}
              </button>
            ))}
          </div>
          <div className="relative w-full sm:w-52">
            <Search className="w-3.5 h-3.5 text-light-muted-text dark:text-dark-muted-text absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
            <Input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={tr("searchDevicesIpsOrDetails")}
              className="h-8 pl-8 text-[12px]"
            />
          </div>
          <Button variant="secondary" size="sm" onClick={exportCSV} disabled={filtered.length === 0}>
            <Download className="w-3.5 h-3.5" />
            <span>{tr("exportCsv")}</span>
          </Button>
          <Button variant="secondary" size="sm" onClick={() => void load()} disabled={loading}>
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? "animate-spin" : ""}`} />
            <span>{tr("refresh")}</span>
          </Button>
        </div>
      </div>

      {/* Audit Log List Card */}
      <div className="rounded-lg bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border audit-list">
        <div className="rounded-t-lg px-4 py-2.5 bg-light-surface-subtle dark:bg-dark-surface-subtle border-b border-light-border dark:border-dark-border flex items-center justify-between text-[11px] font-medium text-light-muted-text dark:text-dark-muted-text">
          <span>{tr("loadedCount", logs.length)}</span>
          <Select
            className="h-7 max-w-[40%] px-2 py-0 text-[12px]"
            aria-label={tr("filterByDevice")}
            value={device}
            onChange={(e) => setDevice(e.target.value)}
          >
            <option value="">{tr("allDevices")}</option>
            {Array.from(
              new Map(logs.filter((l) => l.device_id).map((l) => [l.device_id, l.device_name || l.device_id])),
            ).map(([id, name]) => (
              <option key={id} value={id}>
                {name}
              </option>
            ))}
          </Select>
          <span className="font-mono tabular-nums">{tr("totalCount", filtered.length)}</span>
        </div>

        {filtered.length === 0 ? (
          <div className="py-16 px-4 text-center flex flex-col items-center gap-2.5">
            <ClipboardList className="w-7 h-7 text-light-muted-text dark:text-dark-muted-text opacity-70" />
            <div className="text-[13px] font-medium text-light-on-surface dark:text-dark-on-surface">
              {loading ? tr("loadingAuditLog") : more ? tr("noLoadedMatches", logs.length) : tr("noMatchingEvents")}
            </div>
            {!loading && (
              <p className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
                {tr("auditLogHelp")}
              </p>
            )}
          </div>
        ) : (
          <div className="divide-y divide-light-border/70 dark:divide-dark-border/70">
            <div className="audit-row audit-head sticky top-0 z-10 bg-light-surface dark:bg-dark-surface text-xs font-medium text-light-muted-text dark:text-dark-muted-text">
              <span>{tr("time")}</span>
              <span>{tr("event")}</span>
              <span>{tr("sourceTarget")}</span>
              <span>{tr("details")}</span>
              <span>IP</span>
            </div>
            {filtered.map((item) => {
              const meta = ACTION_META[item.action] ?? {
                label: item.action,
                category: "device" as const,
                badgeCls:
                  "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text",
                icon: <ClipboardList className="w-3.5 h-3.5" />,
              };
              return (
                <div
                  key={item.id}
                  className="audit-row text-[13px] hover:bg-light-surface-subtle/50 dark:hover:bg-dark-surface-subtle/40 transition-colors"
                >
                  <span className="font-mono tabular-nums text-xs text-light-muted-text dark:text-dark-muted-text">
                    {formatTime(item.created_at)}
                  </span>
                  <span
                    className={`inline-flex items-center gap-1.5 justify-self-start max-w-full px-2 py-0.5 rounded-full border text-[11px] font-medium ${meta.badgeCls}`}
                  >
                    {meta.icon}
                    <span className="truncate" data-tip={meta.label} data-tip-truncate>
                      {meta.label}
                    </span>
                  </span>
                  <div className="flex items-center gap-1.5 font-medium">
                    {item.source_device && (
                      <span className="truncate" data-tip={item.source_device} data-tip-truncate>
                        {item.source_device}
                      </span>
                    )}
                    {item.source_device && item.device_name && (
                      <ArrowRight className="w-3.5 h-3.5 text-light-muted-text dark:text-dark-muted-text shrink-0" />
                    )}
                    {item.device_name && (
                      <span className="truncate" data-tip={item.device_name} data-tip-truncate>
                        {item.device_name}
                      </span>
                    )}
                  </div>
                  <div className="text-xs text-light-muted-text dark:text-dark-muted-text">
                    {item.detail && (
                      <details className="group">
                        <summary
                          className="flex cursor-pointer list-none items-center gap-1 [&::-webkit-details-marker]:hidden"
                        >
                          <ChevronRight aria-hidden="true" className="h-3.5 w-3.5 shrink-0 transition-transform group-open:rotate-90" />
                          <span className="min-w-0 truncate group-open:hidden" data-tip={item.detail} data-tip-truncate>{item.detail}</span>
                          <span className="hidden group-open:inline">{tr("details")}</span>
                        </summary>
                        <p className="mt-1 pl-[18px] whitespace-pre-wrap break-all select-text">{item.detail}</p>
                      </details>
                    )}
                  </div>
                  <span className="font-mono text-xs select-text break-all text-light-muted-text dark:text-dark-muted-text">
                    {item.remote_ip}
                  </span>
                </div>
              );
            })}
          </div>
        )}
      </div>
      {loadError && <p role="alert" className="text-center text-xs text-error-text dark:text-hud-danger">{tr("couldNotLoadLogTryAgain")}</p>}
      {more && (
        <Button className="self-center" disabled={loading} onClick={() => void load(true)}>
          {tr("loadMore")}
        </Button>
      )}
    </div>
  );
}
