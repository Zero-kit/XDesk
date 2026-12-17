import { useEffect, useMemo, useState } from "react";
import { Laptop, Monitor, MoreHorizontal, Radio, Server, Trash2, Pencil } from "lucide-react";
import { deleteDevice, Device, updateDevice } from "../lib/api";
import { ClientMode } from "../lib/platform";

interface DevicesPageProps {
  mode: ClientMode;
  devices: Device[];
  localDeviceId: string;
  onRefresh: () => Promise<void>;
  onConnect: (device: Device) => void;
  demoHostActive: boolean;
  onToggleDemoHost: () => void;
}

export function DevicesPage({
  mode,
  devices,
  localDeviceId,
  onRefresh,
  onConnect,
  demoHostActive,
  onToggleDemoHost,
}: DevicesPageProps) {
  const [menuOpenId, setMenuOpenId] = useState<string | null>(null);
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameText, setRenameText] = useState("");

  const sortedDevices = useMemo(() => {
    return [...devices].sort((a, b) => {
      if (localDeviceId) {
        if (a.id === localDeviceId && b.id !== localDeviceId) return -1;
        if (b.id === localDeviceId && a.id !== localDeviceId) return 1;
      }
      return a.id.localeCompare(b.id);
    });
  }, [devices, localDeviceId]);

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

  return (
    <div className="flex flex-col gap-6">
      {/* Compact Helper Bar for Browser Self-Loop Demo (Web only) */}
      {mode === "web" && (
        <div className="rounded-lg bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border px-4 py-3 flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-col gap-0.5">
            <span className="text-[13px] font-medium text-light-on-surface dark:text-dark-on-surface">
              已同步账号名下 {devices.length} 台设备
            </span>
            <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
              浏览器作为纯控制端；若暂无桌面被控端，可在另一标签页开启「浏览器屏幕演示推流」体验真实 WebRTC 串流
            </span>
          </div>

          <button
            type="button"
            onClick={onToggleDemoHost}
            className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-[12px] font-medium border transition-colors ${
              demoHostActive
                ? "bg-emerald-surface border-emerald-border text-emerald-text"
                : "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface hover:border-light-border-strong"
            }`}
          >
            <Radio className="w-3.5 h-3.5" />
            {demoHostActive ? "停止本页屏幕推流" : "开启本页屏幕推流（WebRTC 测试）"}
          </button>
        </div>
      )}

      {devices.length === 0 ? (
        <div className="rounded-lg bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border p-12 text-center flex flex-col items-center gap-3">
          <Monitor className="w-8 h-8 text-light-muted-text dark:text-dark-muted-text" />
          <div className="text-[15px] font-semibold">暂无已注册设备</div>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text max-w-md">
            {mode === "desktop"
              ? "在需要被控的电脑上安装并登录同账号的 XDesk 桌面端，设备上线后会自动出现在这里。"
              : "在需要被控的电脑上安装并登录同账号的 XDesk 桌面端，或者点击上方「开启本页屏幕推流」在浏览器中立即测试 WebRTC 串流。"}
          </p>
        </div>
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4 items-stretch">
          {sortedDevices.map((d) => {
            const isSelf = d.id === localDeviceId;
            const blockSelfConnect = mode === "desktop" && isSelf;
            const canConnect = d.online && d.allow_remote_control && !blockSelfConnect;
            const codecs = d.codecs
              .split(",")
              .map((c) => c.trim())
              .filter(Boolean);

            return (
              <article
                key={d.id}
                className={`relative h-full bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-lg p-6 flex flex-col justify-between gap-4 ${
                  !d.online ? "opacity-75" : ""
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
                          <h2 className="text-[15px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate">
                            {d.name}
                            {isSelf ? " (本机)" : ""}
                          </h2>
                        )}
                        <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text truncate">
                          {d.os} · {d.gpu || "系统默认显卡"}
                        </p>
                      </div>
                    </div>

                    <div className="flex items-center gap-1.5 shrink-0">
                      {d.online ? (
                        <span
                          role="status"
                          className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full border text-[12px] font-medium ${
                            d.allow_remote_control
                              ? "bg-emerald-surface border-emerald-border text-emerald-text"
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
                    <span className="px-2 py-1 rounded-sm bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-on-surface-subtle dark:text-dark-on-surface-subtle font-mono text-[12px] tabular-nums">
                      {d.resolution}
                    </span>
                    <span className="px-2 py-1 rounded-sm bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-on-surface-subtle dark:text-dark-on-surface-subtle font-mono text-[12px] tabular-nums">
                      {d.refresh_rate} Hz
                    </span>
                    {codecs.slice(0, 2).map((c) => (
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
                          ? "设备离线（支持 WOL 唤醒）"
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
