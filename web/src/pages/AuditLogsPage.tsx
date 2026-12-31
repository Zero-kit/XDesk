import { forwardError, forwardTarget } from "../lib/portForward";
import { tr, locale } from "../i18n/index.ts";
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useVirtualizer, useWindowVirtualizer } from "@tanstack/react-virtual";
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
  SlidersHorizontal,
  Trash2,
} from "lucide-react";
import { AuditLog, listAuditLogs } from "../lib/api";
import { Badge, Button, Card, InlineFeedback, Input, SegmentedControl, Select } from "../components/ui";

type AuditFilter = "all" | "session" | "device" | "auth";
type TimeRange = "all" | "24h" | "7d" | "30d";

function auditDetail(log: AuditLog) {
  if (!log.action.startsWith("port_forward.") || !log.detail) return log.detail;
  try {
    const detail = JSON.parse(log.detail) as {
      target_host?: string; target_port?: number; resolved_ip?: string; reason?: string; protocol?: string;
      old_target_host?: string; old_target_port?: number; existing_connections_continue?: boolean;
    };
    if (!detail.target_host || !detail.target_port) return log.detail;
    const target = forwardTarget(detail.target_host, detail.target_port);
    const parts = [
      detail.protocol?.toUpperCase(),
      detail.old_target_host && detail.old_target_port
        ? `${forwardTarget(detail.old_target_host, detail.old_target_port)} → ${target}`
        : target,
    ].filter(Boolean);
    if (detail.resolved_ip) parts.push(tr("forwardResolvedIP", detail.resolved_ip));
    if (detail.existing_connections_continue) parts.push(tr("forwardEditHint"));
    if (detail.reason) {
      const reasons = {
        manual: "forwardAuditManual",
        deleted: "forwardAuditDeleted",
        logged_out: "forwardAuditLogout",
        logout: "forwardAuditLogout",
        session_expired: "forwardAuditLogout",
        account_changed: "forwardAuditLogout",
        client_exit: "forwardAuditExit",
        permission_revoked: "forwardRevoked",
        remote_control_disabled: "forwardDisabled",
        policy_changed: "forwardAuditPolicyChanged",
        port_forward_local_options_changed: "forwardLocalOptionsChanged",
        port_forward_template_changed: "forwardTemplateChanged",
        target_port_denied: "forwardDenied",
        target_address_denied: "forwardDenied",
        disconnected: "forwardOffline",
      } as const;
      const key = reasons[detail.reason as keyof typeof reasons];
      parts.push(key ? tr(key) : forwardError(detail.reason));
    }
    return parts.join(" · ");
  } catch {
    return log.detail;
  }
}

const ACTION_META: Record<
  string,
  { label: string; category: Exclude<AuditFilter, "all">; tone: "neutral" | "success" | "warning" | "danger"; icon: JSX.Element }
> = {
  "port_forward.template_create": {
    get label() { return tr("forwardTemplateCreate"); },
    category: "device",
    tone: "neutral",
    icon: <Pencil className="size-3.5" />,
  },
  "port_forward.template_update": {
    get label() { return tr("forwardTemplateUpdate"); },
    category: "device",
    tone: "neutral",
    icon: <Pencil className="size-3.5" />,
  },
  "port_forward.template_delete": {
    get label() { return tr("forwardTemplateDelete"); },
    category: "device",
    tone: "neutral",
    icon: <Pencil className="size-3.5" />,
  },
  "touch_layout.create": {
    get label() { return tr("touchLayoutCreate"); },
    category: "device",
    tone: "neutral",
    icon: <Pencil className="size-3.5" />,
  },
  "touch_layout.update": {
    get label() { return tr("touchLayoutUpdate"); },
    category: "device",
    tone: "neutral",
    icon: <Pencil className="size-3.5" />,
  },
  "touch_layout.delete": {
    get label() { return tr("touchLayoutDelete"); },
    category: "device",
    tone: "neutral",
    icon: <Pencil className="size-3.5" />,
  },
  "port_forward.enable": {
    get label() { return tr("forwardAuditEnable"); },
    category: "session",
    tone: "success",
    icon: <ArrowRight className="size-3.5" />,
  },
  "port_forward.update": {
    get label() { return tr("forwardAuditUpdate"); },
    category: "session",
    tone: "neutral",
    icon: <Pencil className="size-3.5" />,
  },
  "port_forward.disable": {
    get label() { return tr("forwardAuditDisable"); },
    category: "session",
    tone: "neutral",
    icon: <PhoneOff className="size-3.5" />,
  },
  "port_forward.denied": {
    get label() { return tr("forwardAuditDenied"); },
    category: "session",
    tone: "danger",
    icon: <ShieldAlert className="size-3.5" />,
  },
  "session.tool": {
    get label() { return tr("remoteTools"); },
    category: "session",
    tone: "neutral",
    icon: <Terminal className="w-3.5 h-3.5" />,
  },
  "session.connect": {
    get label() { return tr("remoteConnection"); },
    category: "session",
    tone: "success",
    icon: <Monitor className="w-3.5 h-3.5" />,
  },
  "session.disconnect": {
    get label() { return tr("disconnectLabel"); },
    category: "session",
    tone: "neutral",
    icon: <PhoneOff className="w-3.5 h-3.5" />,
  },
  "session.host_disconnect": {
    get label() { return tr("hostSessionEnded"); },
    category: "session",
    tone: "neutral",
    icon: <PhoneOff className="w-3.5 h-3.5" />,
  },
  "auth.login": {
    get label() { return tr("signIn"); },
    category: "auth",
    tone: "neutral",
    icon: <LogIn className="w-3.5 h-3.5" />,
  },
  "auth.login_failed": {
    get label() { return tr("signInFailed"); },
    category: "auth",
    tone: "danger",
    icon: <ShieldAlert className="w-3.5 h-3.5" />,
  },
  "auth.password": {
    get label() { return tr("changePasswordLabel"); },
    category: "auth",
    tone: "neutral",
    icon: <KeyRound className="w-3.5 h-3.5" />,
  },
  "admin.settings": {
    get label() { return tr("serverSettings"); },
    category: "auth",
    tone: "neutral",
    icon: <SlidersHorizontal className="size-3.5" />,
  },
  "admin.user_create": {
    get label() { return tr("createUser"); },
    category: "auth",
    tone: "success",
    icon: <LogIn className="size-3.5" />,
  },
  "admin.user_password_reset": {
    get label() { return tr("resetPassword"); },
    category: "auth",
    tone: "warning",
    icon: <KeyRound className="size-3.5" />,
  },
  "admin.user_delete": {
    get label() { return tr("auditDeleteUser"); },
    category: "auth",
    tone: "warning",
    icon: <ShieldAlert className="size-3.5" />,
  },
  "account.update_channel": {
    get label() { return tr("auditAccountUpdateChannel"); },
    category: "auth",
    tone: "neutral",
    icon: <SlidersHorizontal className="w-3.5 h-3.5" />,
  },
  "auth.session_revoke": {
    get label() { return tr("revokeSession"); },
    category: "auth",
    tone: "warning",
    icon: <LogOut className="w-3.5 h-3.5" />,
  },
  "device.wake": {
    get label() { return tr("remoteWake"); },
    category: "device",
    tone: "success",
    icon: <Power className="w-3.5 h-3.5" />,
  },
  "device.update": {
    get label() { return tr("updateDevice"); },
    category: "device",
    tone: "neutral",
    icon: <Pencil className="w-3.5 h-3.5" />,
  },
  "device.update_channel": {
    get label() { return tr("auditDeviceUpdateChannel"); },
    category: "device",
    tone: "neutral",
    icon: <SlidersHorizontal className="w-3.5 h-3.5" />,
  },
  "device.update_task": {
    get label() { return tr("auditDeviceUpdateTask"); },
    category: "device",
    tone: "neutral",
    icon: <Download className="w-3.5 h-3.5" />,
  },
  "device.update_agent": {
    get label() { return tr("remoteUpdate"); },
    category: "device",
    tone: "success",
    icon: <Download className="w-3.5 h-3.5" />,
  },
  "device.reboot": {
    get label() { return tr("remoteRestart"); },
    category: "device",
    tone: "warning",
    icon: <RotateCw className="w-3.5 h-3.5" />,
  },
  "device.shutdown": {
    get label() { return tr("remoteShutdown"); },
    category: "device",
    tone: "danger",
    icon: <Power className="w-3.5 h-3.5" />,
  },
  "device.account_pair": {
    get label() { return tr("accountAccessAudit"); },
    category: "device",
    tone: "neutral",
    icon: <KeyRound className="size-3.5" />,
  },
  "device.delete": {
    get label() { return tr("removeDevice"); },
    category: "device",
    tone: "danger",
    icon: <Trash2 className="w-3.5 h-3.5" />,
  },
};

const AuditRow = memo(function AuditRow({ item, detail, time, expanded }: {
  item: AuditLog;
  detail: string;
  time: Intl.DateTimeFormat;
  expanded: Set<number>;
}) {
  const details = useRef<HTMLDetailsElement>(null);
  useLayoutEffect(() => {
    const element = details.current;
    if (!element) return;
    element.open = expanded.has(item.id);
    // A fast scroll may unmount the row before the browser delivers "toggle".
    return () => {
      if (element.open) expanded.add(item.id);
      else expanded.delete(item.id);
    };
  }, [expanded, item.id, detail]);
  const meta = ACTION_META[item.action] ?? {
    label: item.action,
    category: "device" as const,
    tone: "neutral",
    icon: <ClipboardList className="w-3.5 h-3.5" />,
  };
  return (
    <div
      className="audit-row border-t border-border/70 text-[13px] hover:bg-muted/40 transition-colors"
    >
      <span className="font-mono tabular-nums text-xs text-muted-foreground">
        {item.created_at ? time.format(item.created_at * 1000) : "—"}
      </span>
      <Badge tone={meta.tone} className="max-w-full justify-self-start gap-1.5 [&>svg]:shrink-0">
        {meta.icon}
        <span className="min-w-0 [overflow-wrap:anywhere]">
          {meta.label}
        </span>
      </Badge>
      <div className="flex items-start gap-1.5 font-medium">
        {item.source_device && (
          <span className="min-w-0 break-words">
            {item.source_device}
          </span>
        )}
        {item.source_device && (item.device_name || item.device_id) && (
          <ArrowRight aria-hidden="true" className="mt-0.5 w-3.5 h-3.5 text-muted-foreground shrink-0" />
        )}
        {(item.device_name || item.device_id) && (
          <span className="min-w-0 break-words">
            {item.device_name || item.device_id}
          </span>
        )}
      </div>
      <div className="text-xs text-muted-foreground">
        {detail && (
          <details ref={details} className="group">
            <summary
              className="flex cursor-pointer list-none items-center gap-1 [&::-webkit-details-marker]:hidden"
            >
              <ChevronRight aria-hidden="true" className="h-3.5 w-3.5 shrink-0 transition-transform group-open:rotate-90" />
              <span className="min-w-0 truncate group-open:hidden" data-tip={detail} data-tip-truncate>{detail}</span>
              <span className="hidden group-open:inline">{tr("details")}</span>
            </summary>
            <p className="mt-1 pl-[18px] whitespace-pre-wrap break-all select-text">{detail}</p>
          </details>
        )}
      </div>
      <span className="font-mono text-xs select-text break-all text-muted-foreground">
        {item.remote_ip}
      </span>
    </div>
  );
});

function AuditRows({ rows, time }: {
  rows: { item: AuditLog; detail: string }[];
  time: Intl.DateTimeFormat;
}) {
  const list = useRef<HTMLDivElement>(null);
  const expanded = useRef(new Set<number>());
  const [viewport, setViewport] = useState<{ container: HTMLElement | null; margin: number; width: number }>();
  const virtual = rows.length > 80;
  useLayoutEffect(() => {
    const element = list.current;
    if (!element || !virtual) return;
    const shell = element.closest<HTMLElement>("[data-page-scroll]");
    const measure = () => {
      const container = shell && getComputedStyle(shell).overflowY === "auto" ? shell : null;
      const margin = element.getBoundingClientRect().top + (container
        ? container.scrollTop - container.getBoundingClientRect().top : window.scrollY);
      const width = element.clientWidth;
      setViewport(old => old?.container === container && old.margin === margin && old.width === width
        ? old : { container, margin, width });
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element.closest("main") ?? element.closest(".audit-page")!);
    window.addEventListener("resize", measure);
    return () => {
      observer.disconnect();
      window.removeEventListener("resize", measure);
    };
  }, [virtual]);
  const getItemKey = useCallback((index: number) => rows[index].item.id, [rows]);
  const options = {
    count: rows.length,
    getItemKey,
    estimateSize: () => (viewport?.width ?? 0) < 820 ? 120 : 48,
    scrollMargin: viewport?.margin ?? 0,
    overscan: 6,
  };
  // AppShell scrolls its content pane on desktop and the document on mobile.
  const pane = useVirtualizer({
    ...options, enabled: virtual && !!viewport?.container,
    getScrollElement: () => viewport?.container ?? null,
  });
  const page = useWindowVirtualizer({ ...options, enabled: virtual && viewport?.container === null });
  const scroller = viewport?.container ? pane : page;
  useLayoutEffect(() => {
    if (virtual) scroller.measure();
  }, [scroller, virtual, viewport?.width]);
  if (!virtual) return <>{rows.map(({ item, detail }) =>
    <AuditRow key={item.id} item={item} detail={detail} time={time} expanded={expanded.current} />)}</>;
  const visible = scroller.getVirtualItems();
  const offset = (visible[0]?.start ?? options.scrollMargin) - options.scrollMargin;
  return (
    <div ref={list} style={{ height: scroller.getTotalSize() }}>
      <div style={{ transform: `translateY(${offset}px)` }}>
        {visible.map(({ index, key }) => {
          const { item, detail } = rows[index];
          return (
            <div key={key} ref={scroller.measureElement} data-index={index}>
              <AuditRow item={item} detail={detail} time={time} expanded={expanded.current} />
            </div>
          );
        })}
      </div>
    </div>
  );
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
  const active = useRef<AbortController>();
  const load = async (append = false) => {
    active.current?.abort();
    const controller = new AbortController();
    active.current = controller;
    setLoadError(false);
    setLoading(true);
    try {
      const res = await listAuditLogs(append ? logs.at(-1) : undefined, controller.signal);
      if (controller.signal.aborted) return;
      if (!append) setDevice(id => res.logs.some(item => item.device_id === id) ? id : "");
      setLogs(previous => append ? [...previous, ...res.logs] : res.logs);
      setMore(!!res.more);
    } catch {
      if (!controller.signal.aborted) setLoadError(true);
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  };

  useEffect(() => {
    void load();
    return () => active.current?.abort();
  }, [language]);

  const time = useMemo(() => new Intl.DateTimeFormat(language, {
    month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false,
  }), [language]);
  const deviceOptions = useMemo(() => {
    const names = new Map<string, string>();
    for (const { device_id: id, device_name: name } of logs) {
      if (id && !names.has(id)) names.set(id, name || id);
    }
    const counts = new Map<string, number>();
    for (const name of names.values()) counts.set(name, (counts.get(name) ?? 0) + 1);
    return [{ value: "", label: tr("allDevices") }, ...Array.from(names, ([value, label]) =>
      ({ value, label: counts.get(label) === 1 ? label : `${label} · ${value}` }))];
  }, [logs, language]);
  const index = useMemo(() => logs.map(item => {
    const meta = ACTION_META[item.action];
    const category = meta?.category ??
      (item.action.startsWith("auth.") ? "auth" : item.action.startsWith("session.") ? "session" : "device");
    const detail = auditDetail(item);
    const text = [meta?.label, item.action, item.source_device, item.device_id, item.device_name, item.remote_ip,
      detail, detail !== item.detail ? item.detail : ""].join("\n").toLowerCase();
    return { item, detail, category, text };
  }), [logs, language]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    const nowSec = Math.floor(Date.now() / 1000);
    const rangeSec =
      timeRange === "24h" ? 86400 : timeRange === "7d" ? 7 * 86400 : timeRange === "30d" ? 30 * 86400 : 0;
    return index.filter(({ item, category, text }) =>
      (!device || item.device_id === device) && (!rangeSec || item.created_at >= nowSec - rangeSec) &&
      (filter === "all" || filter === category) && (!q || text.includes(q)));
  }, [index, filter, timeRange, query, device]);

  const exportCSV = () => {
    const esc = (v: string) => {
      const text = /^[=+@-]/.test(v.trimStart()) ? "'" + v : v;
      return `"${text.replace(/"/g, '""')}"`;
    };
    const header = [tr("time"), tr("eventType"), tr("sourceDevice"), tr("targetDevice"), tr("details"), tr("remoteIp")].map(esc).join(",");
    const timestamp = new Intl.DateTimeFormat(language, { dateStyle: "short", timeStyle: "medium" });
    const rows = filtered.map(({ item, detail }) => {
      const label = ACTION_META[item.action]?.label || item.action;
      const ts = item.created_at ? timestamp.format(item.created_at * 1000) : "";
      return [
        esc(ts),
        esc(label),
        esc(item.source_device || ""),
        esc(item.device_name || item.device_id || ""),
        esc(detail || ""),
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
    <div className="audit-page flex flex-col gap-5">
      {/* Filter & Search Toolbar */}
      <div className="audit-toolbar">
        <SegmentedControl
          ariaLabel={tr("filterByEventType")}
          value={filter}
          onChange={setFilter}
          options={[
            { value: "all", label: tr("all") },
            { value: "session", label: tr("auditSessions") },
            { value: "device", label: tr("deviceManagement") },
            { value: "auth", label: tr("accountSecurityLabel") },
          ]}
        />

        <Select
          className="h-8 w-full min-w-0 text-xs"
          aria-label={tr("timeRange")}
          data-tip={tr("timeRange")}
          value={timeRange}
          onValueChange={value => setTimeRange(value as TimeRange)}
          options={[
            { value: "all", label: tr("anyTime") },
            { value: "24h", label: "24h" },
            { value: "7d", label: tr("label7Days") },
            { value: "30d", label: tr("label30Days") },
          ]}
        />
        <Select
          className="h-8 w-full min-w-0 text-xs"
          aria-label={tr("filterByDevice")}
          data-tip={tr("filterByDevice")}
          value={device}
          onValueChange={setDevice}
          options={deviceOptions}
        />
        <div className="audit-search relative min-w-0">
          <Search className="w-3.5 h-3.5 text-muted-foreground absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
          <Input
            type="search"
            aria-label={tr("searchDevicesIpsOrDetails")}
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

      {/* Audit Log List Card */}
      <Card className="audit-list p-0 sm:p-0">
        <div className="rounded-t-xl px-4 py-2.5 bg-muted border-b border-border flex items-center justify-between text-[11px] font-medium text-muted-foreground">
          <span>{tr("loadedCount", logs.length)}</span>
          <span className="font-mono tabular-nums">{tr("matchingCount", filtered.length)}</span>
        </div>

        {loadError && <InlineFeedback tone="error" className="p-4 text-center text-sm">{tr("couldNotLoadLogTryAgain")}</InlineFeedback>}
        {filtered.length === 0 && !loadError && (
          <div role="status" className="py-16 px-4 text-center flex flex-col items-center gap-2.5">
            <ClipboardList className="w-7 h-7 text-muted-foreground opacity-70" />
            <div className="text-[13px] font-medium text-card-foreground">
              {loading ? tr("loadingAuditLog") : more ? tr("noLoadedMatches", logs.length) : tr("noMatchingEvents")}
            </div>
            {!loading && (
              <p className="text-[12px] text-muted-foreground">
                {tr("auditLogHelp")}
              </p>
            )}
          </div>
        )}
        {filtered.length > 0 && (
          <div>
            <div className="audit-row audit-head sticky top-0 z-10 border-b border-border bg-card text-xs font-medium text-muted-foreground">
              <span>{tr("time")}</span>
              <span>{tr("event")}</span>
              <span>{tr("sourceTarget")}</span>
              <span>{tr("details")}</span>
              <span>IP</span>
            </div>
            <AuditRows rows={filtered} time={time} />
          </div>
        )}
      </Card>
      {more && (
        <Button className="self-center" disabled={loading} onClick={() => void load(true)}>
          {tr("loadMore")}
        </Button>
      )}
    </div>
  );
}
