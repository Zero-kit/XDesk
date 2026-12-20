import { useEffect, useMemo, useRef, useState } from "react";
import { Laptop, Monitor, MoreHorizontal, Power, RefreshCw, Server, Tag, Trash2, Pencil } from "lucide-react";
import { deleteDevice, Device, fetchDevicePreview, updateDevice, wakeDevice } from "../lib/api";
import { ClientMode } from "../lib/platform";
import { compareSemver } from "../lib/updater";
import { Button, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, Input } from "../components/ui";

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
  const [editingMetaId, setEditingMetaId] = useState<string | null>(null);
  const [metaGroup, setMetaGroup] = useState("");
  const [metaNotes, setMetaNotes] = useState("");
  const [previews, setPreviews] = useState<Record<string, string>>({});
  const [refreshingPreviewId, setRefreshingPreviewId] = useState<string | null>(null);
  const previewsRef = useRef<Record<string, string>>({});
  previewsRef.current = previews;
  const cardElsRef = useRef<Map<string, HTMLElement>>(new Map());
  const visibleIdsRef = useRef<Set<string>>(new Set());
  const previewableSetRef = useRef<Set<string>>(new Set());

  const loadPreview = async (id: string, force = false) => {
    if (force) setRefreshingPreviewId(id);
    const nextUrl = await fetchDevicePreview(id, force);
    if (force) setRefreshingPreviewId((cur) => (cur === id ? null : cur));
    if (!nextUrl) return;
    setPreviews((prev) => {
      const old = prev[id];
      if (old && old !== nextUrl) URL.revokeObjectURL(old);
      return { ...prev, [id]: nextUrl };
    });
  };

  useEffect(() => {
    return () => {
      Object.values(previewsRef.current).forEach((u) => URL.revokeObjectURL(u));
    };
  }, []);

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

  const previewableIds = useMemo(
    () =>
      sortedDevices
        .filter((d) => d.online && d.allow_remote_control && !(mode === "desktop" && d.id === localDeviceId))
        .map((d) => d.id),
    [sortedDevices, mode, localDeviceId],
  );
  const onlinePreviewKey = previewableIds.join(",");
  previewableSetRef.current = new Set(previewableIds);

  useEffect(() => {
    const ids = onlinePreviewKey ? onlinePreviewKey.split(",") : [];
    if (ids.length === 0) {
      visibleIdsRef.current.clear();
      return;
    }
    const idSet = new Set(ids);
    for (const k of Array.from(visibleIdsRef.current)) {
      if (!idSet.has(k)) visibleIdsRef.current.delete(k);
    }

    const fetchVisible = () => {
      if (document.visibilityState !== "visible") return;
      const targets = visibleIdsRef.current.size > 0 ? Array.from(visibleIdsRef.current) : [];
      targets.forEach((id) => {
        if (previewableSetRef.current.has(id)) void loadPreview(id, false);
      });
    };

    let observer: IntersectionObserver | null = null;
    if (typeof IntersectionObserver !== "undefined") {
      observer = new IntersectionObserver(
        (entries) => {
          for (const entry of entries) {
            const id = (entry.target as HTMLElement).dataset.previewId;
            if (!id) continue;
            if (entry.isIntersecting) {
              const wasVisible = visibleIdsRef.current.has(id);
              visibleIdsRef.current.add(id);
              if (!wasVisible && document.visibilityState === "visible" && previewableSetRef.current.has(id)) {
                void loadPreview(id, false);
              }
            } else {
              visibleIdsRef.current.delete(id);
            }
          }
        },
        { rootMargin: "120px" },
      );
      ids.forEach((id) => {
        const el = cardElsRef.current.get(id);
        if (el) observer?.observe(el);
      });
    } else {
      ids.forEach((id) => visibleIdsRef.current.add(id));
      fetchVisible();
    }

    const onVisibility = () => {
      if (document.visibilityState === "visible") fetchVisible();
    };
    document.addEventListener("visibilitychange", onVisibility);
    const timer = window.setInterval(fetchVisible, 22_000);
    return () => {
      observer?.disconnect();
      document.removeEventListener("visibilitychange", onVisibility);
      window.clearInterval(timer);
    };
  }, [onlinePreviewKey]);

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

            const previewUrl = d.online && d.allow_remote_control ? previews[d.id] : undefined;
            const hasMetrics = d.online && ((d.cpu_percent ?? 0) > 0 || (d.mem_percent ?? 0) > 0);

            return (
              <article
                key={d.id}
                data-preview-id={d.id}
                ref={(el) => {
                  if (el) cardElsRef.current.set(d.id, el);
                  else cardElsRef.current.delete(d.id);
                }}
                style={{ animationDelay: `${Math.min(idx, 8) * 35}ms` }}
                className={`animate-card-enter relative h-full bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-lg p-3.5 flex flex-col justify-between gap-3 transition-all duration-200 ${
                  canConnect
                    ? "hover:border-light-on-surface/25 dark:hover:border-dark-on-surface/25 hover:-translate-y-0.5 hover:shadow-sm"
                    : !d.online
                      ? "opacity-75"
                      : ""
                }`}
              >
                <div className="flex flex-col gap-2.5">
                  {/* Uniform 128px Compact Preview Area so all cards align horizontally */}
                  {canConnect ? (
                    <div
                      onClick={() => onConnect(d)}
                      className="group relative w-full h-32 rounded-md overflow-hidden border border-light-border dark:border-dark-border bg-light-surface-subtle dark:bg-dark-surface-subtle flex items-center justify-center cursor-pointer"
                    >
                      {previewUrl ? (
                        <img
                          src={previewUrl}
                          alt={`${d.name} 桌面预览`}
                          className="w-full h-full object-cover transition-transform duration-300 group-hover:scale-[1.02]"
                        />
                      ) : (
                        <div className="flex items-center gap-2 text-light-muted-text dark:text-dark-muted-text">
                          {renderOsIcon(d.os)}
                          <span className="text-[11px]">等待预览画面…</span>
                        </div>
                      )}
                      <button
                        type="button"
                        title="刷新预览画面"
                        aria-label="刷新预览画面"
                        onClick={(e) => {
                          e.stopPropagation();
                          void loadPreview(d.id, true);
                        }}
                        className="absolute top-1.5 right-1.5 p-1.5 rounded-md bg-black/55 text-white/90 hover:bg-black/75 opacity-0 group-hover:opacity-100 transition-opacity backdrop-blur-sm"
                      >
                        <RefreshCw className={`w-3.5 h-3.5 ${refreshingPreviewId === d.id ? "animate-spin" : ""}`} />
                      </button>
                      {hasMetrics && (
                        <div className="absolute bottom-1.5 right-1.5 px-2 py-0.5 rounded bg-black/60 text-white/95 font-mono text-[10px] leading-tight backdrop-blur-sm tabular-nums">
                          CPU {d.cpu_percent ?? 0}% · 内存 {d.mem_percent ?? 0}%
                        </div>
                      )}
                    </div>
                  ) : (
                    <div className="relative w-full h-32 rounded-md overflow-hidden border border-light-border dark:border-dark-border bg-light-surface-subtle dark:bg-dark-surface-subtle flex flex-col items-center justify-center gap-1.5 text-light-muted-text dark:text-dark-muted-text">
                      {renderOsIcon(d.os)}
                      <span className="text-[11px]">
                        {!d.online
                          ? "设备离线"
                          : !d.allow_remote_control
                            ? "已开启隐私隔离"
                            : "当前本机"}
                      </span>
                      {hasMetrics && (
                        <div className="absolute bottom-1.5 right-1.5 px-2 py-0.5 rounded bg-black/60 text-white/95 font-mono text-[10px] leading-tight backdrop-blur-sm tabular-nums">
                          CPU {d.cpu_percent ?? 0}% · 内存 {d.mem_percent ?? 0}%
                        </div>
                      )}
                    </div>
                  )}
                  <header className="flex items-start justify-between gap-2">
                    <div className="flex items-start gap-3 min-w-0">
                      <div className="w-9 h-9 mt-0.5 shrink-0 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border flex items-center justify-center text-light-on-surface dark:text-dark-on-surface">
                        {renderOsIcon(d.os)}
                      </div>
                      <div className="min-w-0">
                        {renamingId === d.id ? (
                          <Input
                            autoFocus
                            value={renameText}
                            onChange={(e) => setRenameText(e.target.value)}
                            onBlur={() => handleRenameSubmit(d.id)}
                            onKeyDown={(e) => e.key === "Enter" && handleRenameSubmit(d.id)}
                            className="h-7 px-2 text-[14px] font-semibold"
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
                          <DropdownMenuContent className="absolute right-0 mt-1 w-36 min-w-0">
                            <DropdownMenuItem
                              onClick={() => {
                                setMenuOpenId(null);
                                setConfirmDeleteId(null);
                                setRenamingId(d.id);
                                setRenameText(d.name);
                              }}
                              className="justify-start gap-2"
                            >
                              <Pencil className="w-3.5 h-3.5" />
                              <span>重命名</span>
                            </DropdownMenuItem>
                            <DropdownMenuItem
                              onClick={() => {
                                setMenuOpenId(null);
                                setConfirmDeleteId(null);
                                setEditingMetaId(d.id);
                                setMetaGroup(d.group_name || "");
                                setMetaNotes(d.notes || "");
                              }}
                              className="justify-start gap-2"
                            >
                              <Tag className="w-3.5 h-3.5" />
                              <span>分组与备注</span>
                            </DropdownMenuItem>
                            <DropdownMenuSeparator />
                            {confirmDeleteId === d.id ? (
                              <DropdownMenuItem
                                danger
                                onClick={() => void handleDelete(d.id)}
                                className="justify-start gap-2 bg-error-surface dark:bg-hud-danger-bg"
                              >
                                <Trash2 className="w-3.5 h-3.5" />
                                <span>确认移除？</span>
                              </DropdownMenuItem>
                            ) : (
                              <DropdownMenuItem
                                danger
                                onClick={() => setConfirmDeleteId(d.id)}
                                className="justify-start gap-2"
                              >
                                <Trash2 className="w-3.5 h-3.5" />
                                <span>移除设备</span>
                              </DropdownMenuItem>
                            )}
                          </DropdownMenuContent>
                        )}
                      </div>
                    </div>
                  </header>

                  {editingMetaId === d.id ? (
                    <div className="flex flex-col gap-1.5 p-2.5 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[12px]">
                      <Input
                        placeholder="分组（如：公司、家里、服务器）"
                        value={metaGroup}
                        onChange={(e) => setMetaGroup(e.target.value)}
                        className="h-8 text-[12px]"
                      />
                      <Input
                        placeholder="备注说明"
                        value={metaNotes}
                        onChange={(e) => setMetaNotes(e.target.value)}
                        className="h-8 text-[12px]"
                      />
                      <div className="flex justify-end gap-1.5">
                        <Button variant="secondary" size="xs" onClick={() => setEditingMetaId(null)}>
                          取消
                        </Button>
                        <Button variant="primary" size="xs" onClick={() => void handleMetaSubmit(d.id)}>
                          保存
                        </Button>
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
                    <Button variant="primary" size="md" className="w-full" onClick={() => onConnect(d)}>
                      {mode === "web" ? "网页直连" : "连接"}
                    </Button>
                  ) : !d.online && !blockSelfConnect && d.mac_address && onlineCount > 0 ? (
                    <div className="flex items-center gap-2">
                      <span className="flex-1 truncate text-[12px] text-light-muted-text dark:text-dark-muted-text">
                        {wakeStatus[d.id] ||
                          (formatLastSeen(d.last_seen_at)
                            ? `离线 · ${formatLastSeen(d.last_seen_at)}`
                            : "设备离线")}
                      </span>
                      <Button
                        variant="secondary"
                        size="sm"
                        className="shrink-0"
                        disabled={wakingId === d.id}
                        onClick={() => void handleWake(d.id)}
                        title={`通过同局域网在线设备向 ${d.mac_address} 发送 Wake-on-LAN 唤醒包`}
                      >
                        <Power className="w-3.5 h-3.5" />
                        {wakingId === d.id ? "唤醒中..." : "唤醒开机"}
                      </Button>
                    </div>
                  ) : (
                    <Button variant="secondary" size="md" className="w-full" disabled>
                      {blockSelfConnect
                        ? "当前本机（不可自连）"
                        : !d.online
                          ? formatLastSeen(d.last_seen_at)
                            ? `离线 · ${formatLastSeen(d.last_seen_at)}`
                            : "设备离线"
                          : "该设备禁止被控"}
                    </Button>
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
