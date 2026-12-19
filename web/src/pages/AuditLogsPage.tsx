import { useEffect, useMemo, useState } from "react";
import {
  ClipboardList,
  KeyRound,
  LogIn,
  Monitor,
  Pencil,
  Power,
  RefreshCw,
  Search,
  Trash2,
} from "lucide-react";
import { AuditLog, listAuditLogs } from "../lib/api";
import { Button, Input } from "../components/ui";

type AuditFilter = "all" | "session" | "device" | "auth";

const ACTION_META: Record<
  string,
  { label: string; category: Exclude<AuditFilter, "all">; badgeCls: string; icon: JSX.Element }
> = {
  "session.connect": {
    label: "远程连接",
    category: "session",
    badgeCls:
      "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online",
    icon: <Monitor className="w-3.5 h-3.5" />,
  },
  "auth.login": {
    label: "账号登录",
    category: "auth",
    badgeCls:
      "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface",
    icon: <LogIn className="w-3.5 h-3.5" />,
  },
  "auth.password": {
    label: "修改密码",
    category: "auth",
    badgeCls:
      "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface",
    icon: <KeyRound className="w-3.5 h-3.5" />,
  },
  "device.wake": {
    label: "远程唤醒",
    category: "device",
    badgeCls:
      "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online",
    icon: <Power className="w-3.5 h-3.5" />,
  },
  "device.update": {
    label: "更新设备",
    category: "device",
    badgeCls:
      "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text",
    icon: <Pencil className="w-3.5 h-3.5" />,
  },
  "device.delete": {
    label: "移除设备",
    category: "device",
    badgeCls:
      "bg-error-surface border-error-border text-error-text dark:bg-hud-danger-bg dark:border-hud-danger/30 dark:text-hud-danger",
    icon: <Trash2 className="w-3.5 h-3.5" />,
  },
};

function formatTime(unixSec: number) {
  if (!unixSec) return "—";
  const d = new Date(unixSec * 1000);
  return d.toLocaleString(undefined, {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}

export function AuditLogsPage() {
  const [logs, setLogs] = useState<AuditLog[]>([]);
  const [loading, setLoading] = useState(true);
  const [filter, setFilter] = useState<AuditFilter>("all");
  const [query, setQuery] = useState("");

  const load = async () => {
    setLoading(true);
    try {
      const res = await listAuditLogs();
      setLogs(res.logs || []);
    } catch {
      setLogs([]);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return logs.filter((item) => {
      const meta = ACTION_META[item.action];
      if (filter !== "all") {
        const cat = meta?.category ?? (item.action.startsWith("auth.") ? "auth" : item.action.startsWith("session.") ? "session" : "device");
        if (cat !== filter) return false;
      }
      if (!q) return true;
      const label = meta?.label || item.action;
      return (
        label.toLowerCase().includes(q) ||
        (item.device_name || "").toLowerCase().includes(q) ||
        (item.detail || "").toLowerCase().includes(q) ||
        (item.remote_ip || "").toLowerCase().includes(q)
      );
    });
  }, [logs, filter, query]);

  return (
    <div className="flex flex-col gap-5">
      {/* Filter & Search Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div
          role="group"
          aria-label="事件类型筛选"
          className="inline-flex items-center p-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border"
        >
          {(
            [
              { id: "all", label: "全部" },
              { id: "session", label: "远程连接" },
              { id: "device", label: "设备管理" },
              { id: "auth", label: "账号安全" },
            ] as const
          ).map((tab) => {
            const active = filter === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => setFilter(tab.id)}
                className={`px-3 py-1 rounded-sm text-[12px] font-medium transition-colors ${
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

        <div className="flex items-center gap-2 flex-1 sm:flex-initial justify-end">
          <div className="relative w-full sm:w-60">
            <Search className="w-3.5 h-3.5 text-light-muted-text dark:text-dark-muted-text absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
            <Input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="搜索设备名、IP 或详情..."
              className="h-8 pl-8 text-[12px]"
            />
          </div>
          <Button variant="secondary" size="sm" onClick={() => void load()} disabled={loading}>
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? "animate-spin" : ""}`} />
            <span>刷新</span>
          </Button>
        </div>
      </div>

      {/* Audit Log List Card */}
      <div className="rounded-lg bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border overflow-hidden">
        <div className="px-4 py-2.5 bg-light-surface-subtle dark:bg-dark-surface-subtle border-b border-light-border dark:border-dark-border flex items-center justify-between text-[11px] font-medium text-light-muted-text dark:text-dark-muted-text">
          <span>事件记录（最近 100 条）</span>
          <span className="font-mono tabular-nums">共 {filtered.length} 条</span>
        </div>

        {filtered.length === 0 ? (
          <div className="py-16 px-4 text-center flex flex-col items-center gap-2.5">
            <ClipboardList className="w-7 h-7 text-light-muted-text dark:text-dark-muted-text opacity-70" />
            <div className="text-[13px] font-medium text-light-on-surface dark:text-dark-on-surface">
              {loading ? "正在加载审计日志…" : "暂无匹配的审计记录"}
            </div>
            {!loading && (
              <p className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
                远程连接、账号登录及设备变更操作都会自动记录在此。
              </p>
            )}
          </div>
        ) : (
          <div className="divide-y divide-light-border/70 dark:divide-dark-border/70">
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
                  className="px-4 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2 hover:bg-light-surface-subtle/50 dark:hover:bg-dark-surface-subtle/40 transition-colors"
                >
                  <div className="flex items-start sm:items-center gap-3 min-w-0">
                    <span
                      className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full border text-[11px] font-medium shrink-0 ${meta.badgeCls}`}
                    >
                      {meta.icon}
                      <span>{meta.label}</span>
                    </span>
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2 text-[13px]">
                        {item.device_name && (
                          <span className="font-medium text-light-on-surface dark:text-dark-on-surface truncate">
                            {item.device_name}
                          </span>
                        )}
                        {item.detail && (
                          <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text truncate">
                            {item.detail}
                          </span>
                        )}
                      </div>
                    </div>
                  </div>

                  <div className="flex items-center gap-3 shrink-0 text-[11px] font-mono text-light-muted-text dark:text-dark-muted-text tabular-nums pl-1 sm:pl-0">
                    {item.remote_ip && (
                      <span className="px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border">
                        {item.remote_ip}
                      </span>
                    )}
                    <span>{formatTime(item.created_at)}</span>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
