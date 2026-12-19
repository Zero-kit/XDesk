import { useEffect, useState } from "react";
import { ClipboardList, RefreshCw, X } from "lucide-react";
import { AuditLog, listAuditLogs } from "../../lib/api";

interface AuditLogsModalProps {
  open: boolean;
  onClose: () => void;
}

const ACTION_LABELS: Record<string, string> = {
  "device.wake": "远程唤醒 (WoL)",
  "device.update": "更新设备",
  "device.delete": "移除设备",
  "session.connect": "远程连接",
};

export function AuditLogsModal({ open, onClose }: AuditLogsModalProps) {
  const [logs, setLogs] = useState<AuditLog[]>([]);
  const [loading, setLoading] = useState(false);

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
    if (open) void load();
  }, [open]);

  if (!open) return null;

  return (
    <div
      className="fixed inset-0 z-50 bg-black/50 backdrop-blur-sm flex items-center justify-center p-4"
      onClick={onClose}
    >
      <div
        className="w-full max-w-2xl max-h-[75vh] bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-xl shadow-xl flex flex-col overflow-hidden"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="px-4 py-3 border-b border-light-border dark:border-dark-border flex items-center justify-between">
          <div className="flex items-center gap-2 text-[14px] font-semibold text-light-on-surface dark:text-dark-on-surface">
            <ClipboardList className="w-4 h-4 text-online" />
            <span>操作审计日志</span>
          </div>
          <div className="flex items-center gap-1">
            <button
              type="button"
              onClick={() => void load()}
              className="p-1.5 rounded hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text"
              title="刷新"
            >
              <RefreshCw className={`w-4 h-4 ${loading ? "animate-spin" : ""}`} />
            </button>
            <button
              type="button"
              onClick={onClose}
              className="p-1.5 rounded hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>
        <div className="flex-1 overflow-y-auto divide-y divide-light-border/60 dark:divide-dark-border/60">
          {logs.length === 0 ? (
            <div className="p-8 text-center text-[13px] text-light-muted-text dark:text-dark-muted-text">
              {loading ? "加载中…" : "暂无审计记录"}
            </div>
          ) : (
            logs.map((item) => (
              <div key={item.id} className="px-4 py-2.5 flex items-center justify-between gap-3 text-[12px]">
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <span className="font-medium text-light-on-surface dark:text-dark-on-surface">
                      {ACTION_LABELS[item.action] || item.action}
                    </span>
                    {item.device_name && (
                      <span className="px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text text-[11px]">
                        {item.device_name}
                      </span>
                    )}
                  </div>
                  <div className="text-light-muted-text dark:text-dark-muted-text mt-0.5 truncate">
                    {[item.detail, item.remote_ip].filter(Boolean).join(" · ")}
                  </div>
                </div>
                <span className="shrink-0 font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text">
                  {new Date(item.created_at * 1000).toLocaleString()}
                </span>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  );
}
