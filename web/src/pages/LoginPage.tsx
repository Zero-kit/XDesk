import React, { useEffect, useState } from "react";
import {
  ArrowRight,
  Check,
  Contrast,
  Download,
  Lock,
  Moon,
  Pencil,
  RefreshCw,
  Sun,
} from "lucide-react";
import { SetupNetworkStep } from "../components/auth/SetupNetworkStep";
import { Button, Input, WindowControls } from "../components/ui";
import { XDeskLogo } from "../components/XDeskLogo";
import {
  AdminSettings,
  fetchAdminSettings,
  HealthInfo,
  login,
  patchAdminSettings,
  register,
  setStoredToken,
  User,
} from "../lib/api";
import {
  clearCustomServerUrl,
  ClientMode,
  getDefaultDesktopServerUrl,
  getServerBaseUrl,
  invokeTauri,
  setCustomServerUrl,
} from "../lib/platform";
import { ThemeMode } from "../lib/theme";
import {
  APP_VERSION,
  checkForUpdates,
  installSilentUpdate,
  subscribeUpdateProgress,
  UpdateCheckResult,
  UpdateProgress,
} from "../lib/updater";

interface LoginPageProps {
  mode: ClientMode;
  health: HealthInfo | null;
  theme: ThemeMode;
  onThemeChange: (t: ThemeMode) => void;
  onServerUrlChange: () => void;
  onSuccess: (user: User, sessionId: string) => void;
}

export function LoginPage({
  mode,
  health,
  theme,
  onThemeChange,
  onServerUrlChange,
  onSuccess,
}: LoginPageProps) {
  const isFirstSetup = health?.initialized === false;
  const [isRegister, setIsRegister] = useState(false);
  const [setupStep, setSetupStep] = useState<1 | 2>(1);
  const [pendingAuth, setPendingAuth] = useState<{ user: User; sessionId: string } | null>(null);
  const [setupAdminCfg, setSetupAdminCfg] = useState<AdminSettings | null>(null);
  const [publicHostDraft, setPublicHostDraft] = useState("");
  const [turnPortDraft, setTurnPortDraft] = useState("");
  const [closeRegAfterSetup, setCloseRegAfterSetup] = useState(true);
  const [savingSetup, setSavingSetup] = useState(false);

  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [editingServer, setEditingServer] = useState(false);
  const [serverDraft, setServerDraft] = useState(() => getServerBaseUrl());
  const [updateInfo, setUpdateInfo] = useState<UpdateCheckResult | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [updating, setUpdating] = useState(false);
  const [updateProgress, setUpdateProgress] = useState<UpdateProgress | null>(null);
  const [updateHint, setUpdateHint] = useState("");

  useEffect(() => {
    if (isFirstSetup) {
      setIsRegister(true);
    }
  }, [isFirstSetup]);

  const serverUrl = getServerBaseUrl();

  const handleCheckUpdate = async () => {
    if (checkingUpdate || updating) return;
    setCheckingUpdate(true);
    setUpdateHint("");
    try {
      const res = await checkForUpdates();
      setUpdateInfo(res);
      if (!res.hasUpdate && !res.isBuilding) {
        setUpdateHint("已是最新");
        window.setTimeout(() => setUpdateHint(""), 3000);
      }
    } catch {
      setUpdateHint("检查失败");
      window.setTimeout(() => setUpdateHint(""), 3000);
    } finally {
      setCheckingUpdate(false);
    }
  };

  const handleInstallUpdate = async () => {
    if (updating || !updateInfo?.downloadUrl) return;
    setUpdating(true);
    setUpdateProgress({ stage: "downloading", downloaded: 0, total: 0, pct: 0 });
    setUpdateHint("");
    const unlisten = await subscribeUpdateProgress((p) => setUpdateProgress(p));
    try {
      const ok = await installSilentUpdate(updateInfo.downloadUrl);
      if (!ok) {
        setUpdating(false);
        setUpdateProgress(null);
        setUpdateHint("更新失败");
        window.setTimeout(() => setUpdateHint(""), 3000);
      }
    } catch {
      setUpdating(false);
      setUpdateProgress(null);
      setUpdateHint("更新失败");
      window.setTimeout(() => setUpdateHint(""), 3000);
    } finally {
      unlisten();
    }
  };

  const handleSaveServerUrl = () => {
    const clean = serverDraft.trim().replace(/\/+$/, "");
    setCustomServerUrl(clean);
    setEditingServer(false);
    if (mode === "desktop") {
      void (async () => {
        const cfg = await invokeTauri<Record<string, unknown>>("get_host_config");
        if (cfg) {
          await invokeTauri("update_host_config", {
            config: { ...cfg, custom_server_url: clean || null },
          });
        }
      })();
    }
    onServerUrlChange();
  };

  const handleResetServerUrl = () => {
    clearCustomServerUrl();
    setServerDraft(getDefaultDesktopServerUrl());
    setEditingServer(false);
    if (mode === "desktop") {
      void (async () => {
        const cfg = await invokeTauri<Record<string, unknown>>("get_host_config");
        if (cfg) {
          await invokeTauri("update_host_config", {
            config: { ...cfg, custom_server_url: null },
          });
        }
      })();
    }
    onServerUrlChange();
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    setLoading(true);
    try {
      let deviceName = mode === "desktop" ? "XDesk 桌面客户端" : "XDesk Web 控制端";
      let clientInfo: string | undefined;
      if (mode === "desktop") {
        const info = await invokeTauri<{ hostname: string; os: string; arch: string }>("get_device_info");
        if (info?.hostname) {
          deviceName = info.hostname;
          clientInfo = `${info.hostname} · ${info.os} (${info.arch})`;
        }
      }
      const registering = isFirstSetup || isRegister;
      const res = registering
        ? await register(username, password, deviceName, clientInfo)
        : await login(username, password, deviceName, clientInfo);
      setStoredToken(res.token);

      if (registering && res.user.is_admin) {
        try {
          const adm = await fetchAdminSettings();
          setSetupAdminCfg(adm);
          setPublicHostDraft(adm.public_host || "");
          setTurnPortDraft(adm.turn_public_port || "");
          setPendingAuth({ user: res.user, sessionId: res.session_id });
          setSetupStep(2);
          return;
        } catch {
          // Fall through directly if admin settings cannot be loaded.
        }
      }

      onSuccess(res.user, res.session_id);
    } catch (err) {
      const msg = err instanceof Error ? err.message : "请求失败";
      if (msg === "invalid_credentials") setError("用户名或密码不正确");
      else if (msg === "registration_closed") setError("管理员已关闭新用户注册");
      else if (msg === "username_already_exists") setError("该用户名已注册");
      else if (msg === "invalid_username_or_password_min_6") setError("请输入至少 2 位用户名且密码不少于 6 位");
      else setError(msg);
    } finally {
      setLoading(false);
    }
  };

  const handleCompleteSetup = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!pendingAuth) return;
    setError("");
    setSavingSetup(true);
    try {
      await patchAdminSettings({
        public_host: publicHostDraft,
        turn_public_port: turnPortDraft,
        registration_open: !closeRegAfterSetup,
      });
      onSuccess(pendingAuth.user, pendingAuth.sessionId);
    } catch (err) {
      const msg = err instanceof Error ? err.message : "保存失败";
      if (msg === "invalid_turn_public_port") {
        setError("对外 STUN / TURN 端口需为 1–65535 的数字");
      } else {
        setError(msg);
      }
    } finally {
      setSavingSetup(false);
    }
  };

  const showWizard = isFirstSetup || setupStep === 2;

  return (
    <div className="min-h-screen w-full flex flex-col items-center justify-center p-6 relative bg-light-background dark:bg-dark-background">
      {mode === "desktop" && (
        <div
          data-tauri-drag-region
          className="fixed top-0 left-0 right-0 h-11 z-10"
        />
      )}
      {/* Subtle Top-Right Theme Toggle + Windows Window Controls */}
      <div className="absolute top-3 right-4 z-20 flex items-center gap-1.5">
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

      {/* Centered Crisp Card */}
      <main
        className={`w-full ${
          setupStep === 2 ? "max-w-[460px]" : "max-w-[400px]"
        } bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-xl p-8 flex flex-col gap-6 shadow-sm transition-all duration-200 animate-page-enter`}
      >
        <header className="flex flex-col items-center text-center gap-4">
          <XDeskLogo className="w-11 h-11 shrink-0" />
          <div className="flex flex-col gap-1">
            <h1 className="text-[22px] font-semibold tracking-tight text-light-on-surface dark:text-dark-on-surface">
              {showWizard
                ? setupStep === 1
                  ? "初始化 XDesk 服务端"
                  : "确认网络与中继配置"
                : mode === "desktop"
                  ? "XDesk 桌面端"
                  : "XDesk Web 控制端"}
            </h1>
            <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
              {showWizard
                ? setupStep === 1
                  ? "第 1 步：创建首个管理员账号，后续可在后台管理成员与中继"
                  : "第 2 步：核对自动识别的公网地址与中继端口，反代部署可在此补填"
                : mode === "desktop"
                  ? "零配置自建低延迟串流 · 登录后自动同步设备"
                  : "零配置浏览器直连自托管远程桌面与低延迟串流"}
            </p>
          </div>

          {showWizard && (
            <div className="w-full flex items-center justify-center gap-2 text-[12px]">
              <span
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full border font-medium transition-colors ${
                  setupStep === 1
                    ? "bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary border-transparent"
                    : "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                }`}
              >
                {setupStep > 1 ? <Check className="w-3.5 h-3.5" /> : <span>1</span>}
                <span>创建管理员</span>
              </span>
              <span className="w-6 h-px bg-light-border dark:bg-dark-border" />
              <span
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full border font-medium transition-colors ${
                  setupStep === 2
                    ? "bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary border-transparent"
                    : "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text"
                }`}
              >
                <span>2</span>
                <span>网络确认</span>
              </span>
            </div>
          )}

          {setupStep === 1 && (
            <>
              {/* Server Status Pill (Desktop allows optional click-to-edit custom URL) */}
              <div className="w-full px-3.5 py-2 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border flex items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 min-w-0">
                  <Lock className="w-3.5 h-3.5 text-light-on-surface-subtle dark:text-dark-on-surface-subtle shrink-0" />
                  <span
                    className="font-mono text-[11px] text-light-on-surface-subtle dark:text-dark-on-surface-subtle truncate"
                    title={serverUrl}
                  >
                    {serverUrl}
                  </span>
                </div>
                <div className="flex items-center gap-2 shrink-0">
                  <span className={`inline-flex items-center gap-1.5 font-mono text-[11px] tabular-nums ${health ? "text-emerald-text dark:text-online" : "text-error"}`}>
                    <span className={`w-2 h-2 rounded-full ${health ? "bg-online" : "bg-error"}`} />
                    {health ? `在线 ${health.rttMs ?? 12}ms` : "离线"}
                  </span>
                  {mode === "desktop" && (
                    <button
                      type="button"
                      title="自定义自建服务器地址"
                      aria-label="自定义自建服务器地址"
                      onClick={() => {
                        setServerDraft(serverUrl);
                        setEditingServer((v) => !v);
                      }}
                      className="p-1 rounded hover:bg-light-surface dark:hover:bg-dark-surface text-light-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface transition-colors"
                    >
                      <Pencil className="w-3 h-3" />
                    </button>
                  )}
                </div>
              </div>

              {mode === "desktop" && editingServer && (
                <div className="w-full p-3 rounded border border-light-border dark:border-dark-border bg-light-background dark:bg-dark-background flex flex-col gap-2 text-left animate-panel-enter">
                  <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
                    自定义服务端地址（如内网 IP 或新域名）
                  </span>
                  <Input
                    type="url"
                    value={serverDraft}
                    onChange={(e) => setServerDraft(e.target.value)}
                    placeholder="https://desk.myserver.io"
                    className="h-8 font-mono text-[12px]"
                  />
                  <div className="flex items-center justify-end gap-2">
                    <Button variant="secondary" size="sm" onClick={handleResetServerUrl}>
                      恢复默认
                    </Button>
                    <Button variant="primary" size="sm" onClick={handleSaveServerUrl}>
                      保存并测速
                    </Button>
                  </div>
                </div>
              )}
            </>
          )}
        </header>

        {setupStep === 1 ? (
          <form key="step-1" className="flex flex-col gap-4 animate-page-enter" onSubmit={handleSubmit}>
            <label className="flex flex-col gap-1.5">
              <span className="text-[13px] font-medium text-light-on-surface dark:text-dark-on-surface">
                {isFirstSetup ? "管理员用户名" : "用户名"}
              </span>
              <Input
                type="text"
                required
                minLength={2}
                autoComplete="username"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="输入用户名（至少 2 位）"
                className="h-10 text-[14px]"
              />
            </label>

            <label className="flex flex-col gap-1.5">
              <span className="text-[13px] font-medium text-light-on-surface dark:text-dark-on-surface">
                密码
              </span>
              <Input
                type="password"
                required
                minLength={6}
                autoComplete={isFirstSetup || isRegister ? "new-password" : "current-password"}
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="输入访问密码（至少 6 位）"
                className="h-10 text-[14px]"
              />
            </label>

            {error && (
              <div className="px-3 py-2 rounded bg-error/10 border border-error/30 text-error text-[12px] animate-panel-enter">
                {error}
              </div>
            )}

            <Button type="submit" variant="primary" size="md" disabled={loading} className="mt-1 w-full !py-2.5 !text-[14px]">
              {loading ? (
                "处理中..."
              ) : isFirstSetup ? (
                <>
                  <span>创建管理员并继续</span>
                  <ArrowRight className="w-4 h-4" />
                </>
              ) : isRegister ? (
                "注册并登录"
              ) : (
                "登录"
              )}
            </Button>
          </form>
        ) : (
          <SetupNetworkStep
            adminCfg={setupAdminCfg}
            publicHost={publicHostDraft}
            turnPublicPort={turnPortDraft}
            closeRegAfterSetup={closeRegAfterSetup}
            saving={savingSetup}
            error={error}
            onPublicHostChange={setPublicHostDraft}
            onTurnPortChange={setTurnPortDraft}
            onCloseRegChange={setCloseRegAfterSetup}
            onSkip={() => pendingAuth && onSuccess(pendingAuth.user, pendingAuth.sessionId)}
            onSubmit={handleCompleteSetup}
          />
        )}

        {!showWizard && (health?.registration_open ?? true) && (
          <div className="text-center text-[12px] text-light-muted-text dark:text-dark-muted-text">
            <button
              type="button"
              onClick={() => {
                setError("");
                setIsRegister((v) => !v);
              }}
              className="hover:text-light-on-surface dark:hover:text-dark-on-surface underline underline-offset-4"
            >
              {isRegister ? "已有账号？返回登录" : "没有账号？注册新账号"}
            </button>
          </div>
        )}

        {setupStep === 1 &&
          (mode === "desktop" ? (
            <div className="pt-3 border-t border-light-border dark:border-dark-border flex flex-col gap-2 text-[12px] text-light-muted-text dark:text-dark-muted-text">
              <div className="flex items-center justify-between">
                <span className="font-mono tabular-nums">v{APP_VERSION}</span>
                {updateInfo?.hasUpdate && updateInfo.downloadUrl ? (
                  <button
                    type="button"
                    disabled={updating}
                    onClick={() => void handleInstallUpdate()}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online font-medium hover:opacity-90 disabled:opacity-60"
                  >
                    <Download className="w-3 h-3" />
                    {updating
                      ? updateProgress?.stage === "verifying"
                        ? "校验中..."
                        : updateProgress?.stage === "installing"
                          ? "安装中..."
                          : updateProgress && updateProgress.pct >= 0
                            ? `下载 ${updateProgress.pct}%`
                            : "下载中..."
                      : `更新到 ${updateInfo.latestVersion}`}
                  </button>
                ) : (
                  <button
                    type="button"
                    disabled={checkingUpdate || updating}
                    onClick={() => void handleCheckUpdate()}
                    className="inline-flex items-center gap-1 hover:text-light-on-surface dark:hover:text-dark-on-surface disabled:opacity-60"
                  >
                    <RefreshCw className={`w-3 h-3 ${checkingUpdate ? "animate-spin" : ""}`} />
                    {checkingUpdate
                      ? "检查中..."
                      : updateInfo?.isBuilding
                        ? `${updateInfo.latestVersion} 构建中`
                        : updateHint || "检查更新"}
                  </button>
                )}
              </div>
              {updating && (
                <div className="flex flex-col gap-1">
                  <div className="w-full h-1.5 rounded-full bg-light-border dark:bg-dark-border overflow-hidden">
                    <div
                      className="h-full rounded-full bg-online transition-all duration-150"
                      style={{
                        width:
                          updateProgress?.stage === "verifying" || updateProgress?.stage === "installing"
                            ? "100%"
                            : updateProgress && updateProgress.pct >= 0
                              ? `${Math.max(4, updateProgress.pct)}%`
                              : "35%",
                      }}
                    />
                  </div>
                  {updateProgress && updateProgress.downloaded > 0 && (
                    <span className="font-mono text-[10px] text-light-muted-text dark:text-dark-muted-text tabular-nums text-right">
                      {(updateProgress.downloaded / 1048576).toFixed(1)}
                      {updateProgress.total > 0 ? ` / ${(updateProgress.total / 1048576).toFixed(1)} MB` : " MB"}
                    </span>
                  )}
                </div>
              )}
            </div>
          ) : (
            <div className="pt-3 border-t border-light-border dark:border-dark-border flex items-center justify-between text-[12px] text-light-muted-text dark:text-dark-muted-text">
              <span className="font-mono tabular-nums">服务端 v{health?.version || APP_VERSION}</span>
              {health?.version && health.version !== APP_VERSION && (
                <span className="font-mono text-[11px] tabular-nums">Web v{APP_VERSION}</span>
              )}
            </div>
          ))}
      </main>
    </div>
  );
}
