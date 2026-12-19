import { useEffect, useMemo, useState } from "react";
import { ClipboardList, Laptop, Monitor, MoreHorizontal, Power, Server, Tag, Trash2, Pencil } from "lucide-react";
import { deleteDevice, Device, updateDevice, wakeDevice } from "../lib/api";
import { ClientMode } from "../lib/platform";
import { compareSemver } from "../lib/updater";
import { AuditLogsModal } from "../components/devices/AuditLogsModal";

interface DevicesPageProps {
  mode: ClientMode;
  devices: Device[];
  localDeviceId: string;
  serverVersion?: string;
  onRefresh: () => Promise<void>;
  onConnect: (device: Device) => void;
}

export function DevicesPage({
  mode,
  devices,
  localDeviceId,
  serverVersion,
  onRefresh,
  onConnect,
}: DevicesPageProps) {
  const [menuOpenId, setMenuOpenId] = useState<string | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameText, setRenameText] = useState("");
  const [wakingId, setWakingId] = useState<string | null>(null);
  const [wakeStatus, setWakeStatus] = useState<Record<string, string>>({});
  const [activeGroup, setActiveGroup] = useState<string>("ALL");
  const [auditOpen, setAuditOpen] = useState(false);
  const [editingMetaId, setEditingMetaId] = useState<string | null>(null);
  const [metaGroup, setMetaGroup] = useState("");
  const [metaNotes, setMetaNotes] = useState("");

  const groups = useMemo(() => {
    const set = new Set<string>();
    for (const d of devices) {
      if (d.group_name?.trim()) set.add(d.group_name.trim());
    }
    return Array.from(set).sort();
  }, [devices]);

  const sortedDevices = useMemo(() => {
    const filtered = activeGroup === "ALL" ? devices : devices.filter((d) => (d.group_name || "") === activeGroup);
    return [...filtered].sort((a, b) => {
      if (localDeviceId) {
        if (a.id === localDeviceId && b.id !== localDeviceId) return -1;
        if (b.id === localDeviceId && a.id !== localDeviceId) return 1;
      }
      if (a.online !== b.online) {
        return a.online ? -1 : 1;
      }
      return a.id.localeCompare(b.id);
    });
  }, [devices, localDeviceId, activeGroup]);

  const formatLastSeen = (ts?: number) => {
    if (!ts || ts <= 0) return "";
    const diffSec = Math.max(0, Math.floor(Date.now() / 1000) - ts);
    if (diffSec < 60) return "刚刚活跃";
    if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前活跃`;
    if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前活跃`;
    return `${Math.floor(diffSec / 86400)} 天前活跃`;
  };

  useEffect(() => {
    if (!menuOpenId) return;
    const onMouseDown = (e: MouseEvent) => {
      if (
        !(e.target instanceof Element) ||
        !e.target.closest(`[data-device-menu="${menuOpenId}"]`)
      ) {
        setMenuOpenId(null);
        setConfirmDeleteId(null);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setMenuOpenId(null);
        setConfirmDeleteId(null);
      }
    };
    document.addEventListener("mousedown", onMouseDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onMouseDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [menuOpenId]);

  const renderOsIcon = (os: string) => {
    const low = os.toLowerCase();
    if (low.includes("mac")) return <Laptop className="w-5 h-5" />;
    if (low.includes("linux")) return <Server className="w-5 h-5" />;
    return <Monitor className="w-5 h-5" />;
  };

  const handleRenameSubmit = async (id: string) => {
    if (!renameText.trim()) {
      setRenamingId(null);
      return;
    }
    try {
      await updateDevice(id, { name: renameText.trim() });
      setRenamingId(null);
      await onRefresh();
    } catch {
      setRenamingId(null);
    }
  };

  const handleMetaSubmit = async (id: string) => {
    try {
      await updateDevice(id, { group_name: metaGroup.trim(), notes: metaNotes.trim() });
      setEditingMetaId(null);
      await onRefresh();
    } catch {
      setEditingMetaId(null);
    }
  };

  const handleDelete = async (id: string) => {
    setMenuOpenId(null);
    setConfirmDeleteId(null);
    try {
      await deleteDevice(id);
      await onRefresh();
    } catch {
      // ignore
    }
  };

  const handleWake = async (id: string) => {
    if (wakingId === id) return;
    setWakingId(id);
    try {
      await wakeDevice(id);
      setWakeStatus((prev) => ({ ...prev, [id]: "已发送唤醒包" }));
    } catch (err) {
      const msg = err instanceof Error ? err.message : "唤醒失败";
      const label =
        msg === "no_online_relay_host"
          ? "需有同账号在线设备代发"
          : msg === "device_mac_unavailable"
            ? "设备未上报 MAC"
            : "唤醒失败";
      setWakeStatus((prev) => ({ ...prev, [id]: label }));
    } finally {
      setWakingId(null);
      window.setTimeout(() => {
        setWakeStatus((prev) => {
          const next = { ...prev };
          delete next[id];
          return next;
        });
      }, 3500);
    }
  };


  const onlineCount = useMemo(() => devices.filter((d) => d.online).length, [devices]);

  return (
    <div className="flex flex-col gap-5">
      {devices.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 text-[12px] text-light-muted-text dark:text-dark-muted-text">
          <div className="flex flex-wrap items-center gap-2">
            <span>
              共 <span className="font-mono font-medium text-light-on-surface dark:text-dark-on-surface">{devices.length}</span> 台设备 ·{" "}
              <span className="font-mono font-medium text-online">{onlineCount}</span> 台在线
            </span>
            {groups.length > 0 && (
              <div className="flex flex-wrap items-center gap-1 ml-2">
                <button
                  type="button"
                  onClick={() => setActiveGroup("ALL")}
                  className={`px-2 py-0.5 rounded-full text-[11px] border ${
                    activeGroup === "ALL"
                      ? "bg-light-on-surface dark:bg-dark-on-surface text-light-surface dark:text-dark-surface border-transparent"
                      : "border-light-border dark:border-dark-border hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                  }`}
                >
                  全部
                </button>
                {groups.map((g) => (
                  <button
                    key={g}
                    type="button"
                    onClick={() => setActiveGroup(g)}
                    className={`px-2 py-0.5 rounded-full text-[11px] border ${
                      activeGroup === g
                        ? "bg-light-on-surface dark:bg-dark-on-surface text-light-surface dark:text-dark-surface border-transparent"
                        : "border-light-border dark:border-dark-border hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                    }`}
                  >
                    {g}
                  </button>
                ))}
              </div>
            )}
          </div>
          <button
            type="button"
            onClick={() => setAuditOpen(true)}
            className="inline-flex items-center gap-1 px-2.5 py-1 rounded border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
          >
            <ClipboardList className="w-3.5 h-3.5" />
            <span>审计日志</span>
          </button>
        </div>
      )}
      {devices.length === 0 ? (
        <div className="rounded-lg bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border p-12 text-center flex flex-col items-center gap-3">
          <Monitor className="w-8 h-8 text-light-muted-text dark:text-dark-muted-text" />
          <div className="text-[15px] font-semibold">暂无已注册设备</div>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text max-w-md">
            在需要被控的电脑上安装并登录同账号的 XDesk 桌面端，设备上线后会自动出现在这里。
          </p>
        </div>
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4 items-stretch">
          {sortedDevices.map((d, idx) => {
            const isSelf = d.id === localDeviceId;
            const blockSelfConnect = mode === "desktop" && isSelf;
            const canConnect = d.online && d.allow_remote_control && !blockSelfConnect;
            const details = [
              d.resolution,
              d.refresh_rate > 0 ? `${d.refresh_rate} Hz` : "",
              ...d.codecs.split(",").map((c) => c.trim()),
            ].filter(Boolean);

            return (
              <article
                key={d.id}
                style={{ animationDelay: `${Math.min(idx, 8) * 35}ms` }}
                className={`animate-card-enter relative h-full bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-lg p-5 flex flex-col justify-between gap-4 transition-all duration-200 ${
                  canConnect
                    ? "hover:border-light-on-surface/25 dark:hover:border-dark-on-surface/25 hover:-translate-y-0.5 hover:shadow-sm"
                    : !d.online
                      ? "opacity-75"
                      : ""
                }`}
              >
                <div className="flex flex-col gap-3.5">
                  <header className="flex items-start justify-between gap-2">
                    <div className="flex items-start gap-3 min-w-0">
                      <div className="w-9 h-9 mt-0.5 shrink-0 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border flex items-center justify-center text-light-on-surface dark:text-dark-on-surface">
                        {renderOsIcon(d.os)}
                      </div>
                      <div className="min-w-0">
                        {renamingId === d.id ? (
                          <input
                            autoFocus
                            value={renameText}
                            onChange={(e) => setRenameText(e.target.value)}
                            onBlur={() => handleRenameSubmit(d.id)}
                            onKeyDown={(e) => e.key === "Enter" && handleRenameSubmit(d.id)}
                            className="w-full px-2 py-0.5 text-[14px] font-semibold rounded border border-light-primary bg-transparent"
                          />
                        ) : (
                          <h2 className="text-[15px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate" title={d.name}>
                            {d.name}
                          </h2>
                        )}
                        <div className="flex flex-wrap items-center gap-1.5 mt-1">
                          {isSelf && (
                            <span className="shrink-0 px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[10px] font-medium text-light-muted-text dark:text-dark-muted-text leading-none">
                              本机
                            </span>
                          )}
                          {d.version && (() => {
                            const outdated =
                              Boolean(serverVersion) && compareSemver(serverVersion!, d.version) > 0;
                            return (
                              <span
                                title={
                                  outdated
                                    ? `客户端 v${d.version} 低于服务端 v${serverVersion}，建议连接后在客户端左下角更新`
                                    : `客户端版本 v${d.version}`
                                }
                                className={`shrink-0 px-1.5 py-0.5 rounded font-mono text-[10px] leading-none ${
                                  outdated
                                    ? "bg-warning/15 text-warning-text dark:text-warning"
                                    : "bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text"
                                }`}
                              >
                                v{d.version}
                              </span>
                            );
                          })()}
                          <span
                            className="text-[12px] text-light-muted-text dark:text-dark-muted-text break-words leading-snug"
                            title={[d.os, d.gpu].filter(Boolean).join(" · ")}
                          >
                            {[d.os, d.gpu].filter(Boolean).join(" · ")}
                          </span>
                        </div>
                      </div>
                    </div>

                    <div className="flex items-center gap-1.5 shrink-0">
                      {d.online ? (
                        <span
                          role="status"
                          className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full border text-[12px] font-medium ${
                            d.allow_remote_control
                              ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                              : "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text"
                          }`}
                        >
                          <span className="relative flex w-2 h-2">
                            {d.allow_remote_control && (
                              <span className="absolute inline-flex h-full w-full rounded-full bg-online opacity-60 animate-pulse-ring" />
                            )}
                            <span
                              className={`relative inline-flex w-2 h-2 rounded-full ${
                                d.allow_remote_control ? "bg-online" : "bg-light-muted-text"
                              }`}
                            />
                          </span>
                          {d.allow_remote_control ? "在线" : "未开启被控"}
                        </span>
                      ) : (
                        <span
                          role="status"
                          className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text text-[12px] font-medium"
                        >
                          <span className="w-2 h-2 rounded-full bg-light-muted-text" />
                          离线
                        </span>
                      )}

                      <div className="relative" data-device-menu={d.id}>
                        <button
                          type="button"
                          aria-label="设备操作"
                          onClick={() => {
                            setConfirmDeleteId(null);
                            setMenuOpenId(menuOpenId === d.id ? null : d.id);
                          }}
                          className="p-1 rounded hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text"
                        >
                          <MoreHorizontal className="w-4 h-4" />
                        </button>
                        {menuOpenId === d.id && (
                          <div className="absolute right-0 mt-1 w-36 bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-md shadow-lg py-1 z-20 text-[12px] animate-modal-enter">
                            <button
                              type="button"
                              onClick={() => {
                                setMenuOpenId(null);
                                setConfirmDeleteId(null);
                                setRenamingId(d.id);
                                setRenameText(d.name);
                              }}
                              className="w-full px-3 py-1.5 text-left flex items-center gap-2 hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                            >
                              <Pencil className="w-3.5 h-3.5" />
                              重命名
                            </button>
                            <button
                              type="button"
                              onClick={() => {
                                setMenuOpenId(null);
                                setConfirmDeleteId(null);
                                setEditingMetaId(d.id);
                                setMetaGroup(d.group_name || "");
                                setMetaNotes(d.notes || "");
                              }}
                              className="w-full px-3 py-1.5 text-left flex items-center gap-2 hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                            >
                              <Tag className="w-3.5 h-3.5" />
                              分组与备注
                            </button>
                            {confirmDeleteId === d.id ? (
                              <button
                                type="button"
                                onClick={() => void handleDelete(d.id)}
                                className="w-full px-3 py-1.5 text-left flex items-center gap-2 bg-error/10 text-error font-medium hover:bg-error/15"
                              >
                                <Trash2 className="w-3.5 h-3.5" />
                                确认移除？
                              </button>
                            ) : (
                              <button
                                type="button"
                                onClick={() => setConfirmDeleteId(d.id)}
                                className="w-full px-3 py-1.5 text-left flex items-center gap-2 text-error hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                              >
                                <Trash2 className="w-3.5 h-3.5" />
                                移除设备
                              </button>
                            )}
                          </div>
                        )}
                      </div>
                    </div>
                  </header>

                  {editingMetaId === d.id ? (
                    <div className="flex flex-col gap-1.5 p-2 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[12px]">
                      <input
                        placeholder="分组（如：公司、家里、服务器）"
                        value={metaGroup}
                        onChange={(e) => setMetaGroup(e.target.value)}
                        className="px-2 py-1 rounded border border-light-border dark:border-dark-border bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface"
                      />
                      <input
                        placeholder="备注说明"
                        value={metaNotes}
                        onChange={(e) => setMetaNotes(e.target.value)}
                        className="px-2 py-1 rounded border border-light-border dark:border-dark-border bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface"
                      />
                      <div className="flex justify-end gap-1.5">
                        <button
                          type="button"
                          onClick={() => setEditingMetaId(null)}
                          className="px-2 py-0.5 rounded border border-light-border dark:border-dark-border text-light-muted-text"
                        >
                          取消
                        </button>
                        <button
                          type="button"
                          onClick={() => void handleMetaSubmit(d.id)}
                          className="px-2 py-0.5 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary"
                        >
                          保存
                        </button>
                      </div>
                    </div>
                  ) : (d.group_name || d.notes) ? (
                    <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-light-muted-text dark:text-dark-muted-text">
                      {d.group_name && (
                        <span className="px-1.5 py-0.5 rounded bg-online/10 text-online font-medium">
                          {d.group_name}
                        </span>
                      )}
                      {d.notes && <span className="truncate" title={d.notes}>{d.notes}</span>}
                    </div>
                  ) : null}
                  <div className="flex flex-wrap gap-1.5">
                    {details.map((c) => (
                      <span
                        key={c}
                        className="px-2 py-1 rounded-sm bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-on-surface-subtle dark:text-dark-on-surface-subtle font-mono text-[12px]"
                      >
                        {c}
                      </span>
                    ))}
                  </div>
                </div>

                <footer className="pt-4 border-t border-light-border dark:border-dark-border">
                  {canConnect ? (
                    <button
                      type="button"
                      onClick={() => onConnect(d)}
                      className="w-full inline-flex items-center justify-center px-4 py-2 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[13px] font-medium hover:opacity-90 active:scale-[0.98] transition-all"
                    >
                      {mode === "web" ? "网页直连" : "连接"}
                    </button>
                  ) : !d.online && !blockSelfConnect && d.mac_address && onlineCount > 0 ? (
                    <div className="flex items-center gap-2">
                      <span className="flex-1 truncate text-[12px] text-light-muted-text dark:text-dark-muted-text">
                        {wakeStatus[d.id] ||
                          (formatLastSeen(d.last_seen_at)
                            ? `离线 · ${formatLastSeen(d.last_seen_at)}`
                            : "设备离线")}
                      </span>
                      <button
                        type="button"
                        disabled={wakingId === d.id}
                        onClick={() => void handleWake(d.id)}
                        title={`通过同局域网在线设备向 ${d.mac_address} 发送 Wake-on-LAN 唤醒包`}
                        className="shrink-0 inline-flex items-center gap-1.5 px-3 py-1.5 rounded border border-light-border dark:border-dark-border text-[12px] font-medium text-light-on-surface dark:text-dark-on-surface hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle active:scale-[0.98] disabled:opacity-60"
                      >
                        <Power className="w-3.5 h-3.5" />
                        {wakingId === d.id ? "唤醒中..." : "唤醒开机"}
                      </button>
                    </div>
                  ) : (
                    <button
                      type="button"
                      disabled
                      className="w-full inline-flex items-center justify-center px-4 py-2 rounded border border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text text-[13px] font-medium opacity-70 cursor-not-allowed"
                    >
                      {blockSelfConnect
                        ? "当前本机（不可自连）"
                        : !d.online
                          ? formatLastSeen(d.last_seen_at)
                            ? `离线 · ${formatLastSeen(d.last_seen_at)}`
                            : "设备离线"
                          : "该设备禁止被控"}
                    </button>
                  )}
                </footer>
              </article>
            );
          })}
        </div>
      )}
      <AuditLogsModal open={auditOpen} onClose={() => setAuditOpen(false)} />
    </div>
  );
}
