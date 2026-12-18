import { useEffect, useMemo, useState } from "react";
import { Laptop, Monitor, MoreHorizontal, Server, Trash2, Pencil } from "lucide-react";
import { deleteDevice, Device, updateDevice } from "../lib/api";
import { ClientMode } from "../lib/platform";

interface DevicesPageProps {
  mode: ClientMode;
  devices: Device[];
  localDeviceId: string;
  onRefresh: () => Promise<void>;
  onConnect: (device: Device) => void;
}

export function DevicesPage({
  mode,
  devices,
  localDeviceId,
  onRefresh,
  onConnect,
}: DevicesPageProps) {
  const [menuOpenId, setMenuOpenId] = useState<string | null>(null);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameText, setRenameText] = useState("");
  const [copiedIpId, setCopiedIpId] = useState<string | null>(null);

  const sortedDevices = useMemo(() => {
    return [...devices].sort((a, b) => {
      if (localDeviceId) {
        if (a.id === localDeviceId && b.id !== localDeviceId) return -1;
        if (b.id === localDeviceId && a.id !== localDeviceId) return 1;
      }
      if (a.online !== b.online) {
        return a.online ? -1 : 1;
      }
      return a.id.localeCompare(b.id);
    });
  }, [devices, localDeviceId]);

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
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setMenuOpenId(null);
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
    await updateDevice(id, { name: renameText.trim() });
    setRenamingId(null);
    await onRefresh();
  };

  const handleDelete = async (id: string) => {
    setMenuOpenId(null);
    await deleteDevice(id);
    await onRefresh();
  };

  const copyTextToClipboard = async (text: string): Promise<boolean> => {
    if (!text) return false;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
        return true;
      }
    } catch {
      // Fallback for non-HTTPS LAN origins where Clipboard API is unavailable.
    }
    try {
      const ta = document.createElement("textarea");
      ta.value = text;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      const ok = document.execCommand("copy");
      document.body.removeChild(ta);
      return ok;
    } catch {
      return false;
    }
  };

  const onlineCount = useMemo(() => devices.filter((d) => d.online).length, [devices]);

  return (
    <div className="flex flex-col gap-5">
      {devices.length > 0 && (
        <div className="flex items-center justify-between text-[12px] text-light-muted-text dark:text-dark-muted-text">
          <span>
            共 <span className="font-mono font-medium text-light-on-surface dark:text-dark-on-surface">{devices.length}</span> 台设备 ·{" "}
            <span className="font-mono font-medium text-online">{onlineCount}</span> 台在线
          </span>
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
          {sortedDevices.map((d) => {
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
                className={`relative h-full bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-lg p-6 flex flex-col justify-between gap-4 transition-colors ${
                  canConnect
                    ? "hover:border-light-on-surface/25 dark:hover:border-dark-on-surface/25"
                    : !d.online
                      ? "opacity-75"
                      : ""
                }`}
              >
                <div className="flex flex-col gap-4">
                  <header className="flex items-start justify-between gap-2">
                    <div className="flex items-center gap-3 min-w-0">
                      <div className="w-10 h-10 shrink-0 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border flex items-center justify-center text-light-on-surface dark:text-dark-on-surface">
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
                          <h2 className="text-[15px] font-semibold text-light-on-surface dark:text-dark-on-surface flex items-center gap-1.5 min-w-0">
                            <span className="truncate" title={d.name}>{d.name}</span>
                            {isSelf && (
                              <span className="shrink-0 px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[11px] font-medium text-light-muted-text dark:text-dark-muted-text">
                                本机
                              </span>
                            )}
                          </h2>
                        )}
                        <p
                          className="text-[13px] text-light-muted-text dark:text-dark-muted-text break-words leading-snug mt-0.5"
                          title={[d.os, d.gpu].filter(Boolean).join(" · ")}
                        >
                          {[d.os, d.gpu].filter(Boolean).join(" · ")}
                        </p>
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
                          <span
                            className={`w-2 h-2 rounded-full ${
                              d.allow_remote_control ? "bg-online" : "bg-light-muted-text"
                            }`}
                          />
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
                          onClick={() => setMenuOpenId(menuOpenId === d.id ? null : d.id)}
                          className="p-1 rounded hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text"
                        >
                          <MoreHorizontal className="w-4 h-4" />
                        </button>
                        {menuOpenId === d.id && (
                          <div className="absolute right-0 mt-1 w-32 bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-md shadow-lg py-1 z-20 text-[12px]">
                            <button
                              type="button"
                              onClick={() => {
                                setMenuOpenId(null);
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
                              onClick={() => handleDelete(d.id)}
                              className="w-full px-3 py-1.5 text-left flex items-center gap-2 text-error hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                            >
                              <Trash2 className="w-3.5 h-3.5" />
                              移除设备
                            </button>
                          </div>
                        )}
                      </div>
                    </div>
                  </header>

                  <div className="flex flex-wrap gap-1.5">
                    {d.lan_ip && (
                      <button
                        type="button"
                        title="点击复制局域网 IP"
                        onClick={() => {
                          void copyTextToClipboard(d.lan_ip || "").then((ok) => {
                            if (!ok) return;
                            setCopiedIpId(d.id);
                            window.setTimeout(() => {
                              setCopiedIpId((cur) => (cur === d.id ? null : cur));
                            }, 1500);
                          });
                        }}
                        className="px-2 py-1 rounded-sm bg-light-surface-subtle dark:bg-dark-surface-subtle hover:bg-light-border/60 dark:hover:bg-dark-border/60 text-light-on-surface-subtle dark:text-dark-on-surface-subtle font-mono text-[12px] transition-colors"
                      >
                        {copiedIpId === d.id ? "已复制 IP" : d.lan_ip}
                      </button>
                    )}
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
                      className="w-full inline-flex items-center justify-center px-4 py-2 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[13px] font-medium hover:opacity-90 transition-opacity"
                    >
                      {mode === "web" ? "网页直连" : "连接"}
                    </button>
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
    </div>
  );
}
