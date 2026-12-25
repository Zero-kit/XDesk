import { locale, tr } from "../i18n/index.ts";
import { LanguageSelect } from "../i18n/LanguageSelect";
import React, { useEffect, useId, useState } from "react";
import {
  ArrowRight,
  Check,
  Contrast,
  Download,
  Eye,
  EyeOff,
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
  getDesktopInfo,
  ClientMode,
  getDefaultDesktopServerUrl,
  getServerBaseUrl,
  invokeTauri,
  setCustomServerUrl,
} from "../lib/platform";
import { ThemeMode } from "../lib/theme";
import {
  checkForUpdates,
  installSilentUpdate,
  subscribeUpdateProgress,
  UpdateCheckResult,
  UpdateProgress,
} from "../lib/updater";
import { APP_VERSION } from "../lib/product";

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
  const [passwordVisible, setPasswordVisible] = useState(false);
  const passwordId = useId();
  const [error, setError] = useState("");
  const language = locale();
  useEffect(() => {
    setError("");
    setUpdateHint("");
  }, [language]);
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
        setUpdateHint(tr("upToDate"));
        window.setTimeout(() => setUpdateHint(""), 3000);
      }
    } catch {
      setUpdateHint(tr("checkFailed"));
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
        setUpdateHint(tr("updateFailed"));
        window.setTimeout(() => setUpdateHint(""), 3000);
      }
    } catch {
      setUpdating(false);
      setUpdateProgress(null);
      setUpdateHint(tr("updateFailed"));
      window.setTimeout(() => setUpdateHint(""), 3000);
    } finally {
      unlisten();
    }
  };

  const saveServerUrl = (url: string) => {
    const clean = url.trim().replace(/\/+$/, "");
    setCustomServerUrl(clean);
    if (serverUrl !== getServerBaseUrl()) {
      setIsRegister(false);
      setSetupStep(1);
      setPendingAuth(null);
      setSetupAdminCfg(null);
      setError("");
    }
    setServerDraft(clean || getDefaultDesktopServerUrl());
    setEditingServer(false);
    if (mode === "desktop") {
      void invokeTauri<Record<string, unknown>>("get_host_config").then((cfg) => {
        if (cfg) return invokeTauri("update_host_config", {
          config: { ...cfg, custom_server_url: clean || null },
        });
      });
    }
    onServerUrlChange();
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    setLoading(true);
    try {
      let deviceName = mode === "desktop" ? tr("xdeskDesktopClient") : tr("xdeskWebClient");
      let clientInfo: string | undefined;
      if (mode === "desktop") {
        const info = await getDesktopInfo();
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
      setError(err instanceof Error ? err.message : tr("requestFailed"));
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
      setError(err instanceof Error ? err.message : tr("saveFailed"));
    } finally {
      setSavingSetup(false);
    }
  };

  const showWizard = isFirstSetup || setupStep === 2;

  return (
    <div className="min-h-screen w-full flex flex-col items-center justify-center px-6 pb-6 pt-16 relative bg-light-background dark:bg-dark-background">
      {mode === "desktop" && (
        <div
          data-tauri-drag-region
          className="fixed top-0 left-0 right-0 h-11 z-10"
        />
      )}
      {/* Language, theme and window controls */}
      <div className="absolute top-3 right-4 z-20 flex items-center gap-1.5">
        <LanguageSelect />
        <div
          role="group"
          aria-label={tr("theme")}
          className="inline-flex items-center p-0.5 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border"
        >
          {(
            [
              { id: "light", label: tr("light"), icon: <Sun className="w-4 h-4" /> },
              { id: "dark", label: tr("dark"), icon: <Moon className="w-4 h-4" /> },
              { id: "system", label: tr("system"), icon: <Contrast className="w-4 h-4" /> },
            ] as const
          ).map((t) => {
            const active = theme === t.id;
            return (
              <button
                key={t.id}
                type="button"
                aria-label={t.label} data-tip={t.label}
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
                  ? tr("setUpXdeskServer")
                  : tr("reviewNetworkAndRelaySettings")
                : mode === "desktop"
                  ? tr("xdeskDesktopLabel")
                  : tr("xdeskWebClient")}
            </h1>
            <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
              {showWizard
                ? setupStep === 1
                  ? tr("adminStepHelp")
                  : tr("networkStepHelp")
                : mode === "desktop"
                  ? tr("desktopLoginSubtitle")
                  : tr("webLoginSubtitle")}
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
                <span>{tr("createAdmin")}</span>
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
                <span>{tr("checkNetwork")}</span>
              </span>
            </div>
          )}

          {setupStep === 1 && (
            <>
              {/* Server Status Pill (Desktop allows optional click-to-edit custom URL) */}
              <div className="w-full px-3.5 py-2 rounded-lg bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 min-w-0 max-w-full">
                  <Lock className="w-3.5 h-3.5 text-light-on-surface-subtle dark:text-dark-on-surface-subtle shrink-0" />
                  <span
                    className="font-mono text-[11px] text-light-on-surface-subtle dark:text-dark-on-surface-subtle break-all"
                  >
                    {serverUrl}
                  </span>
                </div>
                <div className="flex items-center gap-2 shrink-0">
                  <span className={`inline-flex items-center gap-1.5 font-mono text-[11px] tabular-nums ${health ? "text-emerald-text dark:text-online" : "text-error-text dark:text-hud-danger"}`}>
                    <span className={`w-2 h-2 rounded-full ${health ? "bg-online" : "bg-error"}`} />
                    {!health ? tr("offline") : health.rttMs == null ? tr("online") : tr("onlineMs", health.rttMs)}
                  </span>
                  {mode === "desktop" && (
                    <button
                      type="button"
                      data-tip={tr("customServerAddress")}
                      aria-label={tr("customServerAddress")}
                      onClick={() => {
                        setServerDraft(serverUrl);
                        setEditingServer((v) => !v);
                      }}
                      className="p-1 rounded-md hover:bg-light-surface dark:hover:bg-dark-surface text-light-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface transition-colors"
                    >
                      <Pencil className="w-3 h-3 dark:text-dark-muted-text" />
                    </button>
                  )}
                </div>
              </div>

              {mode === "desktop" && editingServer && (
                <div className="w-full p-3 rounded-lg border border-light-border dark:border-dark-border bg-light-background dark:bg-dark-background flex flex-col gap-2 text-left animate-panel-enter">
                  <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
                    {tr("serverAddressHint")}
                  </span>
                  <Input
                    type="url"
                    autoFocus
                    aria-label={tr("serverAddressHint")}
                    value={serverDraft}
                    onKeyDown={(e) => {
                      if (e.nativeEvent.isComposing || !["Enter", "Escape"].includes(e.key)) return;
                      e.preventDefault();
                      if (e.key === "Enter") saveServerUrl(serverDraft);
                      else setEditingServer(false);
                    }}
                    onChange={(e) => setServerDraft(e.target.value)}
                    placeholder="https://desk.myserver.io"
                    className="h-8 font-mono text-[12px]"
                  />
                  <div className="flex items-center justify-end gap-2">
                    <Button variant="secondary" size="sm" onClick={() => saveServerUrl("")}>
                      {tr("reset")}
                    </Button>
                    <Button variant="primary" size="sm" onClick={() => saveServerUrl(serverDraft)}>
                      {tr("saveAndTest")}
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
                {isFirstSetup ? tr("adminUsername") : tr("username")}
              </span>
              <Input
                type="text"
                required
                minLength={2}
                autoComplete="username"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder={tr("usernameAtLeast2Characters")}
                className="h-10 text-[14px]"
              />
            </label>

            <div className="flex flex-col gap-1.5">
              <label htmlFor={passwordId} className="text-[13px] font-medium text-light-on-surface dark:text-dark-on-surface">
                {tr("password")}
              </label>
              <div className="relative">
                <Input
                  id={passwordId}
                  type={passwordVisible ? "text" : "password"}
                  required
                  minLength={6}
                  autoComplete={isFirstSetup || isRegister ? "new-password" : "current-password"}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder={tr("passwordAtLeast6Characters")}
                  className="h-10 pr-11 text-[14px] [&::-ms-reveal]:hidden"
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="absolute inset-y-0 right-0 h-10 w-10 px-0 text-light-muted-text dark:text-dark-muted-text"
                  aria-label={tr(passwordVisible ? "hidePassword" : "showPassword")}
                  data-tip={tr(passwordVisible ? "hidePassword" : "showPassword")}
                  aria-controls={passwordId}
                  onClick={() => setPasswordVisible(v => !v)}
                >
                  {passwordVisible ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                </Button>
              </div>
            </div>

            {error && (
              <div className="px-3 py-2 rounded-md border border-error-border bg-error-surface text-error-text dark:border-hud-danger/30 dark:bg-hud-danger-bg dark:text-hud-danger text-[12px] animate-panel-enter">
                {error}
              </div>
            )}

            <Button type="submit" variant="primary" size="md" disabled={loading} className="mt-1 h-10 w-full text-[14px]">
              {loading ? (
                tr("processing")
              ) : isFirstSetup ? (
                <>
                  <span>{tr("createAdminAndContinue")}</span>
                  <ArrowRight className="w-4 h-4" />
                </>
              ) : isRegister ? (
                tr("registerAndSignIn")
              ) : (
                tr("signInLabel")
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
              {isRegister ? tr("alreadyRegisteredSignIn") : tr("needAnAccountRegister")}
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
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online font-medium hover:opacity-90 disabled:opacity-60"
                  >
                    <Download className="w-3 h-3" />
                    {updating
                      ? updateProgress?.stage === "verifying"
                        ? tr("verifying")
                        : updateProgress?.stage === "installing"
                          ? tr("installing")
                          : updateProgress && updateProgress.pct >= 0
                            ? tr("downloadPercent", updateProgress.pct)
                            : tr("downloadBusy")
                      : tr("updateTo", updateInfo.latestVersion)}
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
                      ? tr("checkingLabel")
                      : updateInfo?.isBuilding
                        ? tr("building", updateInfo.latestVersion)
                        : updateHint || tr("checkForUpdates")}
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
          ) : health?.version ? (
            <div className="pt-3 border-t border-light-border dark:border-dark-border flex items-center justify-between text-[12px] text-light-muted-text dark:text-dark-muted-text">
              <span className="font-mono tabular-nums">{tr("serverV")}{health.version}</span>
              {health?.version !== APP_VERSION && (
                <span className="font-mono text-[11px] tabular-nums">Web v{APP_VERSION}</span>
              )}
            </div>
          ) : (
            <span className="self-center font-mono text-[11px] tabular-nums text-light-muted-text dark:text-dark-muted-text">
              Web v{APP_VERSION}
            </span>
          ))}
      </main>
    </div>
  );
}
