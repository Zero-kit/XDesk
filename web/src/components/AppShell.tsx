import React, { useEffect, useState } from "react";
import {
  ClipboardList,
  Download,
  Laptop,
  Monitor,
  Moon,
  RefreshCw,
  Search,
  Server,
  ShieldCheck,
  SlidersHorizontal,
  Sun,
  Contrast,
  X,
} from "lucide-react";
import { WindowControls } from "./ui";
import { XDeskLogo } from "./XDeskLogo";
import { Device, HealthInfo } from "../lib/api";
import { ClientMode, getServerBaseUrl } from "../lib/platform";
import { ThemeMode } from "../lib/theme";
import {
  APP_VERSION,
  checkForUpdates,
  installSilentUpdate,
  openExternalUrl,
  UpdateCheckResult,
} from "../lib/updater";

export type NavTab = "devices" | "stream-input" | "local-host" | "audit" | "account";

interface AppShellProps {
  mode: ClientMode;
  activeTab: NavTab;
  onTabChange: (tab: NavTab) => void;
  theme: ThemeMode;
  onThemeChange: (t: ThemeMode) => void;
  devices: Device[];
  localDeviceId?: string;
  onConnectDevice: (device: Device) => void;
  health: HealthInfo | null;
  hostRunning: boolean;
  children: React.ReactNode;
}

export function AppShell({
  mode,
  activeTab,
  onTabChange,
  theme,
  onThemeChange,
  devices,
  localDeviceId = "",
  onConnectDevice,
  health,
  hostRunning,
  children,
}: AppShellProps) {
  const [cmdOpen, setCmdOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [selectedIdx, setSelectedIdx] = useState(0);
  const [updateInfo, setUpdateInfo] = useState<UpdateCheckResult | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [updateHint, setUpdateHint] = useState("");
  const [updateErrorDetail, setUpdateErrorDetail] = useState("");

  const runUpdateCheck = async (manual: boolean) => {
    if (checkingUpdate || updating) return;
    setCheckingUpdate(true);
    setUpdateErrorDetail("");
    if (manual) setUpdateHint("");
    try {
      const res = await checkForUpdates(mode === "web" ? (health?.version || APP_VERSION) : undefined);
      setUpdateInfo(res);
      if (manual && !res.hasUpdate && !res.isBuilding) {
        setUpdateHint("已是最新");
        window.setTimeout(() => setUpdateHint(""), 3000);
      }
    } catch (err) {
      const detail = err instanceof Error ? err.message : String(err || "检查失败");
      setUpdateErrorDetail(detail);
      if (manual) {
        setUpdateHint("检查失败");
        window.setTimeout(() => setUpdateHint(""), 3000);
      }
    } finally {
      setCheckingUpdate(false);
    }
  };

  const handleSilentUpdate = async () => {
    if (updating) return;
    setUpdating(true);
    setUpdateHint("");
    setUpdateErrorDetail("");
    try {
      const fresh = await checkForUpdates();
      setUpdateInfo(fresh);
      if (!fresh.hasUpdate || !fresh.downloadUrl) {
        setUpdating(false);
        setUpdateHint("安装包尚未就绪");
        setUpdateErrorDetail(
          fresh.isBuilding
            ? `v${fresh.latestVersion} 桌面端安装包仍在构建中`
            : "当前未检测到可用更新包",
        );
        window.setTimeout(() => setUpdateHint(""), 3000);
        return;
      }
      const ok = await installSilentUpdate(fresh.downloadUrl);
      if (!ok) {
        setUpdating(false);
        setUpdateHint("更新失败");
        setUpdateErrorDetail("安装命令未返回成功");
        window.setTimeout(() => setUpdateHint(""), 3000);
      }
    } catch (err) {
      const detail = err instanceof Error ? err.message : String(err || "更新失败");
      setUpdating(false);
      setUpdateHint("更新失败");
      setUpdateErrorDetail(detail);
      window.setTimeout(() => setUpdateHint(""), 3000);
    }
  };

  useEffect(() => {
    if (mode === "desktop") {
      void runUpdateCheck(false);
    }
  }, [mode]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setCmdOpen((prev) => !prev);
      } else if (e.key === "Escape") {
        setCmdOpen(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  useEffect(() => {
    setSelectedIdx(0);
  }, [cmdOpen, query]);

  const navItems: { id: NavTab; label: string; icon: React.ReactNode; desktopOnly?: boolean }[] = [
    { id: "devices", label: "我的设备", icon: <Monitor className="w-[18px] h-[18px]" /> },
    { id: "stream-input", label: "串流与输入", icon: <SlidersHorizontal className="w-[18px] h-[18px]" /> },
    { id: "local-host", label: "本机被控", icon: <Server className="w-[18px] h-[18px]" />, desktopOnly: true },
    { id: "audit", label: "审计日志", icon: <ClipboardList className="w-[18px] h-[18px]" /> },
    { id: "account", label: "账号与安全", icon: <ShieldCheck className="w-[18px] h-[18px]" /> },
  ];

  const visibleNav = navItems.filter((n) => (mode === "desktop" ? true : !n.desktopOnly));
  const currentTitle = visibleNav.find((n) => n.id === activeTab)?.label || "我的设备";
  const serverHost = (() => {
    try {
      return new URL(getServerBaseUrl()).host;
    } catch {
      return getServerBaseUrl();
    }
  })();

  const filteredDevices = devices.filter(
    (d) =>
      d.name.toLowerCase().includes(query.trim().toLowerCase()) ||
      d.gpu.toLowerCase().includes(query.trim().toLowerCase()) ||
      d.os.toLowerCase().includes(query.trim().toLowerCase()),
  );

  return (
    <div className="md:h-screen md:overflow-hidden min-h-screen flex flex-col bg-light-background dark:bg-dark-background text-light-on-background dark:text-dark-on-background">
      <div className="flex-1 flex flex-col md:flex-row min-h-0 md:overflow-hidden">
        {/* Slim Left Sidebar (220px) */}
        <aside
          className={`md:w-[220px] shrink-0 md:overflow-y-auto bg-light-surface dark:bg-dark-surface border-b md:border-b-0 md:border-r border-light-border dark:border-dark-border flex flex-col justify-between p-4 gap-4 ${
            mode === "desktop" ? "md:pt-9 relative" : ""
          }`}
        >
          {mode === "desktop" && (
            <div
              data-tauri-drag-region
              className="hidden md:block absolute top-0 left-0 right-0 h-9"
            />
          )}
          <div className="flex flex-col gap-6">
            {/* Brand Logo */}
            <div className="flex items-center justify-between gap-2 px-2 pt-0.5">
              <div className="flex items-center gap-2 min-w-0">
                <XDeskLogo className="w-7 h-7 shrink-0" />
                <span className="text-[18px] font-semibold tracking-tight text-light-on-surface dark:text-dark-on-surface">
                  XDesk
                </span>
              </div>
              <div className="flex items-center gap-1.5 shrink-0">
                <span
                  className="md:hidden inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text tabular-nums"
                  title={health ? `服务端在线 · ${health.rttMs ?? 12}ms` : "服务端离线"}
                >
                  <span className={`w-1.5 h-1.5 rounded-full ${health ? "bg-online" : "bg-light-muted-text"}`} />
                  v{health?.version || APP_VERSION}
                </span>
                {mode === "web" && (
                  <span className="text-[11px] px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text font-medium">
                    Web 控制端
                  </span>
                )}
              </div>
            </div>

            {/* Navigation */}
            <nav aria-label="主导航" className="flex md:flex-col gap-1 overflow-x-auto">
              {visibleNav.map((item) => {
                const active = item.id === activeTab;
                return (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => onTabChange(item.id)}
                    aria-current={active ? "page" : undefined}
                    className={`flex items-center gap-2.5 px-2.5 py-2 rounded text-[13px] font-medium whitespace-nowrap active:scale-[0.98] transition-all duration-150 ${
                      active
                        ? "bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface"
                        : "text-light-muted-text dark:text-dark-muted-text hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle hover:text-light-on-surface dark:hover:text-dark-on-surface"
                    }`}
                  >
                    {item.icon}
                    <span>{item.label}</span>
                  </button>
                );
              })}
            </nav>
          </div>

          {/* Bottom Compact Status Card */}
          <div className="hidden md:flex rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border p-2.5 flex-col gap-1.5">
            <div className="flex flex-col gap-0.5" title={getServerBaseUrl()}>
              <div className="flex items-center justify-between gap-1.5">
                <span className="inline-flex items-center gap-1.5 text-[12px] font-medium text-light-on-surface-subtle dark:text-dark-on-surface-subtle">
                  <span className={`w-2 h-2 rounded-full shrink-0 ${health ? "bg-online" : "bg-light-muted-text"}`} />
                  <span>{health ? "服务端在线" : "服务端离线"}</span>
                </span>
                {health && (
                  <span className="font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text tabular-nums shrink-0">
                    {health.rttMs ?? 12}ms
                  </span>
                )}
              </div>
              <div className="flex items-center justify-between gap-1.5">
                <span className="font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text truncate leading-snug">
                  {serverHost}
                </span>
                {mode === "desktop" && health?.version && (
                  <span
                    className="font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text tabular-nums shrink-0"
                    title={`服务端版本 v${health.version}`}
                  >
                    v{health.version}
                  </span>
                )}
              </div>
            </div>
            {mode === "desktop" ? (
              <>
                <div className="flex items-center gap-1.5 pt-1.5 border-t border-light-border dark:border-dark-border">
                  <span className={`w-2 h-2 rounded-full shrink-0 ${hostRunning ? "bg-online" : "bg-light-muted-text"}`} />
                  <span className="text-[12px] font-medium text-light-on-surface-subtle dark:text-dark-on-surface-subtle">
                    本机被控: {hostRunning ? "运行中" : "已暂停"}
                  </span>
                </div>
                <div className="flex items-center justify-between gap-1.5 pt-1.5 border-t border-light-border dark:border-dark-border">
                  <span className="font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text tabular-nums">
                    v{APP_VERSION}
                  </span>
                  {updating ? (
                    <span className="inline-flex items-center gap-1 text-[11px] text-emerald-text font-medium">
                      <RefreshCw className="w-3 h-3 animate-spin" />
                      更新中...
                    </span>
                  ) : checkingUpdate ? (
                    <span className="inline-flex items-center gap-1 text-[11px] text-light-muted-text dark:text-dark-muted-text">
                      <RefreshCw className="w-3 h-3 animate-spin" />
                      检查中
                    </span>
                  ) : updateHint === "更新失败" ? (
                    <button
                      type="button"
                      onClick={() => void handleSilentUpdate()}
                      title={updateErrorDetail || undefined}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-error-surface border border-error-border text-error-text dark:bg-hud-danger-bg dark:border-hud-danger/30 dark:text-hud-danger text-[11px] font-medium"
                    >
                      <RefreshCw className="w-3 h-3" />
                      更新失败·重试
                    </button>
                  ) : updateInfo?.hasUpdate ? (
                    <button
                      type="button"
                      onClick={() => void handleSilentUpdate()}
                      title={updateErrorDetail || `最新 v${updateInfo.latestVersion} · 点击静默更新并重启`}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online text-[11px] font-medium hover:opacity-90"
                    >
                      <Download className="w-3 h-3" />
                      {updateInfo.isRebuild ? "新版构建 · 更新" : `v${updateInfo.latestVersion} · 更新`}
                    </button>
                  ) : updateInfo?.isBuilding ? (
                    <button
                      type="button"
                      onClick={() => void runUpdateCheck(true)}
                      title={updateErrorDetail || `v${updateInfo.latestVersion} 安装包仍在构建中，点击重新检查`}
                      className="inline-flex items-center gap-1 text-[11px] text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface transition-colors"
                    >
                      <RefreshCw className="w-3 h-3" />
                      {updateHint || `v${updateInfo.latestVersion} 构建中`}
                    </button>
                  ) : (
                    <button
                      type="button"
                      onClick={() => void runUpdateCheck(true)}
                      title={updateErrorDetail || undefined}
                      className="inline-flex items-center gap-1 text-[11px] text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface transition-colors"
                    >
                      <RefreshCw className="w-3 h-3" />
                      {updateHint || "检查更新"}
                    </button>
                  )}
                </div>
              </>
            ) : (
              <div className="flex items-center justify-between gap-1.5 pt-1.5 border-t border-light-border dark:border-dark-border">
                <span
                  className="font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text tabular-nums truncate"
                  title={
                    health?.version && health.version !== APP_VERSION
                      ? `服务端 v${health.version} · 浏览器缓存 Web v${APP_VERSION}（可强刷页面）`
                      : `服务端版本 v${health?.version || APP_VERSION}`
                  }
                >
                  服务端 v{health?.version || APP_VERSION}
                </span>
                {checkingUpdate ? (
                  <span className="inline-flex items-center gap-1 text-[11px] text-light-muted-text dark:text-dark-muted-text shrink-0">
                    <RefreshCw className="w-3 h-3 animate-spin" />
                    检查中
                  </span>
                ) : updateInfo?.hasUpdate ? (
                  <button
                    type="button"
                    onClick={() => void openExternalUrl(updateInfo.releaseUrl)}
                    title={`发现新版本 v${updateInfo.latestVersion}，点击查看 Release`}
                    className="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online text-[11px] font-medium hover:opacity-90 shrink-0"
                  >
                    v{updateInfo.latestVersion} · 查看
                  </button>
                ) : (
                  <button
                    type="button"
                    onClick={() => void runUpdateCheck(true)}
                    title={updateErrorDetail || "检查服务端是否有新版本"}
                    className="inline-flex items-center gap-1 text-[11px] text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface transition-colors shrink-0"
                  >
                    <RefreshCw className="w-3 h-3" />
                    {updateHint || "检查更新"}
                  </button>
                )}
              </div>
            )}
          </div>
        </aside>

        {/* Main Workspace */}
        <div className="flex-1 flex flex-col min-w-0 min-h-0 md:overflow-hidden">
          {/* Top Header Bar (Strict 2-Control Rule: Search ⌘K + Theme Toggle) */}
          <header
            data-tauri-drag-region={mode === "desktop" ? true : undefined}
            className="h-14 bg-light-surface dark:bg-dark-surface border-b border-light-border dark:border-dark-border px-6 flex items-center justify-between gap-4 shrink-0"
          >
            <h1
              data-tauri-drag-region={mode === "desktop" ? true : undefined}
              className="text-[18px] font-semibold text-light-on-surface dark:text-dark-on-surface tracking-tight"
            >
              {currentTitle}
            </h1>

            <div className="flex items-center gap-2">
              <button
                type="button"
                aria-label="搜索设备"
                onClick={() => setCmdOpen(true)}
                className="flex items-center justify-center sm:justify-between gap-3 w-8 sm:w-56 sm:px-3 h-8 rounded bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text hover:border-light-border-strong dark:hover:border-dark-border-strong transition-colors"
              >
                <span className="flex items-center gap-1.5 text-[13px]">
                  <Search className="w-4 h-4 shrink-0" />
                  <span className="hidden sm:inline">搜索设备...</span>
                </span>
                <kbd className="hidden sm:inline-block px-1.5 py-0.5 rounded-sm bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border font-mono text-[11px] text-light-on-surface-subtle dark:text-dark-on-surface-subtle">
                  {typeof navigator !== "undefined" && /mac/i.test(navigator.userAgent) ? "⌘K" : "Ctrl+K"}
                </kbd>
              </button>

              <div
                role="group"
                aria-label="主题切换"
                className="inline-flex items-center p-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border"
              >
                {(
                  [
                    { id: "light", label: "浅色模式", icon: <Sun className="w-4 h-4" /> },
                    { id: "dark", label: "深色模式", icon: <Moon className="w-4 h-4" /> },
                    { id: "system", label: "跟随系统", icon: <Contrast className="w-4 h-4" /> },
                  ] as const
                ).map((t) => {
                  const active = theme === t.id;
                  return (
                    <button
                      key={t.id}
                      type="button"
                      aria-label={t.label}
                      aria-pressed={active}
                      onClick={() => onThemeChange(t.id)}
                      className={`w-7 h-7 rounded-sm flex items-center justify-center transition-colors ${
                        active
                          ? "bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface shadow-sm"
                          : "text-light-on-surface-subtle dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface"
                      }`}
                    >
                      {t.icon}
                    </button>
                  );
                })}
              </div>
              {mode === "desktop" && <WindowControls />}
            </div>
          </header>

          <div className="flex-1 md:overflow-y-auto">
            <main className="p-6 max-w-[1200px] w-full mx-auto">{children}</main>
          </div>
        </div>
      </div>

      {/* ⌘K Command Palette Modal */}
      {cmdOpen && (
        <div
          className="fixed inset-0 z-50 bg-black/40 backdrop-blur-sm flex items-start justify-center pt-24 p-4 animate-backdrop-enter"
          onClick={() => setCmdOpen(false)}
        >
          <div
            className="w-full max-w-lg bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-xl shadow-2xl overflow-hidden animate-modal-enter"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="flex items-center gap-2.5 px-4 py-3 border-b border-light-border dark:border-dark-border">
              <Search className="w-4 h-4 text-light-muted-text dark:text-dark-muted-text shrink-0" />
              <input
                autoFocus
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (filteredDevices.length === 0) return;
                  if (e.key === "ArrowDown") {
                    e.preventDefault();
                    setSelectedIdx((i) => (i + 1) % filteredDevices.length);
                  } else if (e.key === "ArrowUp") {
                    e.preventDefault();
                    setSelectedIdx((i) => (i - 1 + filteredDevices.length) % filteredDevices.length);
                  } else if (e.key === "Enter") {
                    e.preventDefault();
                    const target = filteredDevices[selectedIdx] ?? filteredDevices[0];
                    if (!target) return;
                    const blocked =
                      !target.online ||
                      !target.allow_remote_control ||
                      (mode === "desktop" && Boolean(localDeviceId) && target.id === localDeviceId);
                    if (!blocked) {
                      setCmdOpen(false);
                      onConnectDevice(target);
                    }
                  }
                }}
                placeholder="输入设备名、系统或显卡型号快速连接..."
                className="flex-1 bg-transparent text-[14px] focus:outline-none focus-visible:!shadow-none text-light-on-surface dark:text-dark-on-surface placeholder:text-light-muted-text"
              />
              <button
                type="button"
                onClick={() => setCmdOpen(false)}
                className="p-1 rounded hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text"
              >
                <X className="w-4 h-4" />
              </button>
            </div>

            <div className="max-h-72 overflow-y-auto p-2 divide-y divide-light-border/50 dark:divide-dark-border/50">
              {filteredDevices.length === 0 ? (
                <div className="py-8 text-center text-[13px] text-light-muted-text dark:text-dark-muted-text">
                  未找到匹配设备
                </div>
              ) : (
                filteredDevices.map((d, idx) => {
                  const isSelfBlocked =
                    mode === "desktop" && Boolean(localDeviceId) && d.id === localDeviceId;
                  const isSelected = idx === selectedIdx;
                  return (
                    <button
                      key={d.id}
                      type="button"
                      disabled={!d.online || !d.allow_remote_control || isSelfBlocked}
                      onMouseEnter={() => setSelectedIdx(idx)}
                      onClick={() => {
                        setCmdOpen(false);
                        onConnectDevice(d);
                      }}
                      className={`w-full px-3 py-2.5 rounded flex items-center justify-between gap-3 text-left transition-colors disabled:opacity-50 ${
                        isSelected
                          ? "bg-light-surface-subtle dark:bg-dark-surface-subtle"
                          : "hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                      }`}
                    >
                      <div className="flex items-center gap-2.5 min-w-0">
                        <Laptop className="w-4 h-4 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                        <div className="min-w-0">
                          <div className="text-[13px] font-medium truncate" title={d.name}>
                            {d.name}
                            {isSelfBlocked ? " (本机)" : ""}
                          </div>
                          <div
                            className="text-[12px] text-light-muted-text dark:text-dark-muted-text break-words leading-snug"
                            title={[d.os, d.gpu].filter(Boolean).join(" · ")}
                          >
                            {[d.os, d.gpu].filter(Boolean).join(" · ")}
                          </div>
                        </div>
                      </div>
                      <span className="font-mono text-[12px] shrink-0 text-light-muted-text dark:text-dark-muted-text">
                        {isSelfBlocked
                          ? "本机"
                          : !d.online
                            ? "离线"
                            : !d.allow_remote_control
                              ? "禁止被控"
                              : "连接 →"}
                      </span>
                    </button>
                  );
                })
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
