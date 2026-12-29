import { displayVersion } from "../lib/semver";
import { UpdateDownload } from "../components/UpdateDownload";
import { sessionClient } from "../lib/sessionDisplay";
import { passwordError } from "../lib/password";
import { locale, tr } from "../i18n/index.ts";
import { LanguageSelect } from "../i18n/LanguageSelect";
import React, { useEffect, useId, useRef, useState } from "react";
import {
  ArrowRight,
  Check,
  Download,
  Eye,
  EyeOff,
  RefreshCw,
} from "lucide-react";
import { ServerConnection } from "../components/auth/ServerConnection";
import { SetupNetworkStep } from "../components/auth/SetupNetworkStep";
import { Button, Input, WindowControls } from "../components/ui";
import { XDeskLogo } from "../components/XDeskLogo";
import {
  ApiError,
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
  getCustomServerUrl,
  getServerBaseUrl,
  ClientMode,
} from "../lib/platform";
import type { ThemeMode } from "../lib/theme";
import { ThemeControl } from "../components/ThemeControl";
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
  hostAllowed: boolean;
  health: HealthInfo | null;
  theme: ThemeMode;
  onThemeChange: (t: ThemeMode) => void;
  onLoginIntent: () => void;
  checkingHealth: boolean;
  onRetry: () => void;
  onServerUrlChange: (health: HealthInfo) => void;
  onSuccess: (user: User, sessionId: string, address?: string) => void;
}

export function LoginPage({
  mode,
  hostAllowed,
  health,
  theme,
  onThemeChange,
  onLoginIntent,
  checkingHealth,
  onRetry,
  onServerUrlChange,
  onSuccess,
}: LoginPageProps) {
  const [setupRequested, setSetupRequested] = useState(false);
  const [setupToken, setSetupToken] = useState("");
  const serverVersion = displayVersion(health?.version);
  const legacySetup = health?.initialized === false;
  const isFirstSetup = legacySetup || (setupRequested && health?.registration_open === false);
  const [isRegister, setIsRegister] = useState(false);
  const [setupStep, setSetupStep] = useState<1 | 2>(1);
  const setupAddress = useRef<string>();
  const [pendingAuth, setPendingAuth] = useState<{ user: User; sessionId: string } | null>(null);
  const [setupAdminCfg, setSetupAdminCfg] = useState<AdminSettings | null>(null);
  const [publicHostDraft, setPublicHostDraft] = useState("");
  const [turnPortDraft, setTurnPortDraft] = useState("");
  const [closeRegAfterSetup, setCloseRegAfterSetup] = useState(true);
  const [savingSetup, setSavingSetup] = useState(false);

  const [username, setUsername] = useState("");
  const [factor, setFactor] = useState<string | null>(null);
  const [password, setPassword] = useState("");
  const [passwordVisible, setPasswordVisible] = useState(false);
  const passwordId = useId();
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [editingServer, setEditingServer] = useState(false);
  const [showInitialAddress, setShowInitialAddress] = useState(true);
  const needsInitialAddress = showInitialAddress && mode === "desktop" &&
    !health && !checkingHealth && !getCustomServerUrl();
  const serverEditorOpen = editingServer || needsInitialAddress;
  const [updateInfo, setUpdateInfo] = useState<UpdateCheckResult | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [updating, setUpdating] = useState(false);
  const installing = useRef(false);
  const [updateProgress, setUpdateProgress] = useState<UpdateProgress | null>(null);
  const [updateNotice, setUpdateNotice] = useState<{ text: string; expires: boolean }>();
  const updateHint = updateNotice?.text ?? "";
  const language = locale();

  useEffect(() => {
    setError("");
    setUpdateNotice(undefined);
  }, [language]);

  useEffect(() => {
    if (!updateNotice?.expires) return;
    const timer = window.setTimeout(() => setUpdateNotice(undefined), 3000);
    return () => window.clearTimeout(timer);
  }, [updateNotice]);

  useEffect(() => {
    if (!health?.registration_open) setIsRegister(false);
    if (health?.registration_open) {
      setSetupRequested(false);
      setSetupToken("");
    }
  }, [health]);

  const handleCheckUpdate = async () => {
    if (checkingUpdate || updating) return;
    setCheckingUpdate(true);
    setUpdateNotice(undefined);
    try {
      const res = await checkForUpdates();
      setUpdateInfo(res);
      if (!res.hasUpdate && !res.isBuilding) {
        setUpdateNotice({ text: tr("upToDate"), expires: true });
      }
    } catch {
      setUpdateNotice({ text: tr("checkFailed"), expires: true });
    } finally {
      setCheckingUpdate(false);
    }
  };

  const handleInstallUpdate = async () => {
    if (installing.current || !updateInfo?.downloadUrl) return;
    installing.current = true;
    let installerWillExit = false;
    setUpdating(true);
    setUpdateProgress({ stage: "downloading", downloaded: 0, total: 0, pct: 0 });
    setUpdateNotice(undefined);
    let unlisten: (() => void) | undefined;
    try {
      unlisten = await subscribeUpdateProgress((p) => setUpdateProgress(p));
      const ok = await installSilentUpdate(updateInfo.downloadUrl);
      if (ok) {
        installerWillExit = !updateInfo.manualInstall;
        if (!installerWillExit) setUpdateNotice({ text: tr("guidePackageManagerOpened"), expires: false });
        return;
      }
    } catch {
      // IPC errors and installer failures use the same retry state.
    } finally {
      try { unlisten?.(); } catch { /* Best-effort listener removal. */ }
      if (!installerWillExit) {
        installing.current = false;
        setUpdating(false);
        setUpdateProgress(null);
      }
    }
    setUpdateNotice({ text: tr("updateFailed"), expires: true });
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (loading || serverEditorOpen || !health) return;
    const issue = passwordError(password, isFirstSetup || isRegister);
    if (issue) {
      setError(tr(issue));
      return;
    }
    onLoginIntent();
    setError("");
    setLoading(true);
    try {
      let deviceName = mode === "desktop" ? "XDesk" : sessionClient(navigator.userAgent);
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
        ? await register(username, password, deviceName, clientInfo, isFirstSetup && !legacySetup ? setupToken.trim() : undefined)
        : await login(username, password, deviceName, clientInfo, factor?.trim());
      if (!res?.token || !res.session_id || !res.user?.id) {
        setError(tr("serverUnexpectedResponse"));
        return;
      }
      setStoredToken(res.token);

      if (registering && res.user.is_admin) {
        setSetupToken("");
        setPassword("");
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
      if (err instanceof ApiError && (err.code === "factor_required" || err.code === "invalid_factor")) setFactor("");
      setError(err instanceof ApiError && err.code === "registration_closed" && isFirstSetup
        ? tr("setupUnavailable") : err instanceof ApiError ? err.message : tr("serverUnreachable"));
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
      const patch: Parameters<typeof patchAdminSettings>[0] = {};
      if (publicHostDraft !== (setupAdminCfg?.public_host || "")) patch.public_host = publicHostDraft;
      if (turnPortDraft !== (setupAdminCfg?.turn_public_port || "")) patch.turn_public_port = turnPortDraft;
      if (Boolean(setupAdminCfg?.registration_open) !== !closeRegAfterSetup) patch.registration_open = !closeRegAfterSetup;
      if (Object.keys(patch).length) await patchAdminSettings(patch);
      onSuccess(pendingAuth.user, pendingAuth.sessionId, setupAddress.current);
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("saveFailed"));
    } finally {
      setSavingSetup(false);
    }
  };

  const showWizard = isFirstSetup || setupStep === 2;

  return (
    <div className="min-h-dvh w-full flex flex-col items-center justify-center px-6 pb-6 pt-16 relative bg-background">
      {mode === "desktop" && (
        <div
          data-tauri-drag-region
          className="fixed top-0 left-0 right-0 h-11 z-10"
        />
      )}
      {/* Language, theme and window controls */}
      <div className="absolute top-3 right-4 z-20 flex items-center gap-1.5">
        <LanguageSelect />
        <ThemeControl value={theme} onChange={onThemeChange} />
        {mode === "desktop" && <WindowControls />}
      </div>

      {/* Centered Crisp Card */}
      <main
        className={`w-full ${
          setupStep === 2 ? "max-w-[460px]" : "max-w-[400px]"
        } bg-card  border border-border  rounded-xl px-5 py-6 sm:p-8 flex flex-col gap-6 shadow-sm animate-page-enter`}
      >
        <header className="flex flex-col items-center text-center gap-4">
          <XDeskLogo className="w-11 h-11 shrink-0" />
          <div className="flex flex-col gap-1">
            <h1 className="text-[22px] font-semibold tracking-tight text-card-foreground">
              {showWizard
                ? setupStep === 1
                  ? tr("setUpXdeskServer")
                  : tr("reviewNetworkAndRelaySettings")
                : mode === "desktop"
                  ? tr("xdeskDesktopLabel")
                  : tr("xdeskWebClient")}
            </h1>
            <p className="text-[13px] text-muted-foreground">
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
            <div className="w-full flex flex-wrap items-center justify-center gap-2 text-[12px]">
              <span
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full border font-medium transition-colors ${
                  setupStep === 1
                    ? "bg-primary text-primary-foreground   border-transparent"
                    : "bg-emerald-surface border-emerald-border text-emerald-text"
                }`}
              >
                {setupStep > 1 ? <Check className="w-3.5 h-3.5" /> : <span>1</span>}
                <span>{tr("createAdmin")}</span>
              </span>
              <span className="hidden w-6 h-px bg-border min-[400px]:block" />
              <span
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full border font-medium transition-colors ${
                  setupStep === 2
                    ? "bg-primary text-primary-foreground   border-transparent"
                    : "bg-muted  border-border  text-muted-foreground "
                }`}
              >
                <span>2</span>
                <span>{tr("checkNetwork")}</span>
              </span>
            </div>
          )}

          {setupStep === 1 && (
            <ServerConnection
              health={health}
              checking={checkingHealth}
              disabled={loading}
              editable={mode === "desktop"}
              editing={serverEditorOpen}
              initialAddress={needsInitialAddress}
              onEditingChange={open => {
                if (open) onLoginIntent();
                setShowInitialAddress(false);
                setEditingServer(open);
                setError("");
              }}
              onRetry={onRetry}
              onVerified={(result, changed) => {
                if (changed) {
                  setFactor(null);
                  setPassword("");
                  setPasswordVisible(false);
                  setIsRegister(false);
                  setSetupRequested(false);
                  setSetupToken("");
                }
                onServerUrlChange(result);
              }}
            />
          )}
        </header>

        {setupStep === 1 ? (
          <form key="step-1" className="flex flex-col gap-4 animate-page-enter" onSubmit={handleSubmit}>
            <label className="flex flex-col gap-1.5">
              <span className="text-[13px] font-medium text-card-foreground">
                {isFirstSetup ? tr("adminUsername") : tr("username")}
              </span>
              <Input
                type="text"
                required
                minLength={2}
                autoComplete="username"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder={tr("atLeast2Characters")}
                className="h-10 text-[14px]"
              />
            </label>

            <div className="flex flex-col gap-1.5">
              <label htmlFor={passwordId} className="text-[13px] font-medium text-card-foreground">
                {tr("password")}
              </label>
              <div className="relative">
                <Input
                  id={passwordId}
                  type={passwordVisible ? "text" : "password"}
                  required
                  autoComplete={isFirstSetup || isRegister ? "new-password" : "current-password"}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder={tr(isFirstSetup || isRegister ? "atLeast15Characters" : "password")}
                  className="h-10 pr-11 text-[14px] [&::-ms-reveal]:hidden"
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="absolute inset-y-px right-px h-auto min-h-0 w-10 px-0 text-muted-foreground"
                  aria-label={tr(passwordVisible ? "hidePassword" : "showPassword")}
                  data-tip={tr(passwordVisible ? "hidePassword" : "showPassword")}
                  aria-controls={passwordId}
                  onClick={() => setPasswordVisible(v => !v)}
                >
                  {passwordVisible ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                </Button>
              </div>
            </div>

            {isFirstSetup && !legacySetup && <label className="grid gap-1.5 text-[13px] font-medium">
              {tr("setupToken")}
              <Input required type="password" autoComplete="off" value={setupToken} placeholder={tr("setupTokenTip")}
                onChange={e => setSetupToken(e.target.value)} className="h-10 text-[14px]" />
            </label>}
            {factor !== null && !isRegister && !isFirstSetup && <label className="grid gap-1 text-sm">{tr("factorCode")}
              <Input autoFocus required autoComplete="one-time-code" value={factor} onChange={e => setFactor(e.target.value)} />
            </label>}
            {error && (
              <div role="alert" className="px-3 py-2 rounded-md border border-error-border bg-error-surface text-error-text text-[12px] animate-panel-enter">
                {error}
              </div>
            )}

            {hostAllowed && <p className="text-xs leading-relaxed text-muted-foreground">{tr("hostSignInNotice")}</p>}
            <Button type="submit" variant="primary" size="md" disabled={loading || serverEditorOpen || !health} className="mt-1 h-10 w-full text-[14px]">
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
            serverUrl={getServerBaseUrl()}
            onAddress={address => { setupAddress.current = address; }}
            adminCfg={setupAdminCfg}
            publicHost={publicHostDraft}
            turnPublicPort={turnPortDraft}
            closeRegAfterSetup={closeRegAfterSetup}
            saving={savingSetup}
            error={error}
            onPublicHostChange={setPublicHostDraft}
            onTurnPortChange={setTurnPortDraft}
            onCloseRegChange={setCloseRegAfterSetup}
            onSkip={() => pendingAuth && onSuccess(pendingAuth.user, pendingAuth.sessionId, setupAddress.current)}
            onSubmit={handleCompleteSetup}
          />
        )}

        {setupStep === 1 && !legacySetup && !serverEditorOpen && health?.registration_open === false && (
          <button type="button" disabled={loading}
            className="text-center text-[12px] text-muted-foreground hover:text-card-foreground underline underline-offset-4"
            onClick={() => {
              setError("");
              setFactor(null);
              setPassword("");
              setSetupToken("");
              setSetupRequested(!setupRequested);
            }}>
            {isFirstSetup ? tr("alreadyRegisteredSignIn") : tr("initialAdmin")}
          </button>
        )}

        {!showWizard && !serverEditorOpen && health?.registration_open && (
          <div className="text-center text-[12px] text-muted-foreground">
            <button
              type="button"
              onClick={() => {
                setError("");
                setFactor(null);
                setIsRegister((v) => !v);
              }}
              className="hover:text-card-foreground underline underline-offset-4"
            >
              {isRegister ? tr("alreadyRegisteredSignIn") : tr("needAnAccountRegister")}
            </button>
          </div>
        )}

        {setupStep === 1 &&
          (mode === "desktop" ? (
            <div className="pt-3 border-t border-border flex flex-col gap-2 text-[12px] text-muted-foreground">
              <div className="flex flex-wrap items-center justify-between gap-2 [overflow-wrap:anywhere]">
                <span className="font-mono tabular-nums">v{APP_VERSION}</span>
                {updateInfo?.hasUpdate && updateInfo.downloadUrl ? (
                  <button
                    type="button"
                    disabled={updating}
                    onClick={() => void handleInstallUpdate()}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-emerald-surface border border-emerald-border text-emerald-text font-medium hover:opacity-90 disabled:opacity-60"
                  >
                    <Download className="w-3 h-3" />
                    {updating
                      ? updateProgress?.stage === "verifying"
                        ? tr("verifying")
                        : updateProgress?.stage === "installing"
                          ? tr(updateInfo.manualInstall ? "guidePackageManager" : "installing")
                          : updateProgress && updateProgress.pct >= 0
                            ? tr("downloadPercent", updateProgress.pct)
                            : tr("downloadBusy")
                      : updateInfo.isRebuild ? tr("newBuildUpdate") : tr("updateTo", updateInfo.latestVersion)}
                  </button>
                ) : (
                  <button
                    type="button"
                    disabled={checkingUpdate || updating}
                    onClick={() => void handleCheckUpdate()}
                    className="inline-flex items-center gap-1 hover:text-card-foreground disabled:opacity-60"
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
                <UpdateDownload progress={updateProgress} />
              )}
              {updateInfo?.hasUpdate && updateInfo.downloadUrl && updateHint && (
                <p role="status">{updateHint}</p>
              )}
            </div>
          ) : serverVersion ? (
            <div className="pt-3 border-t border-border flex items-center justify-between text-[12px] text-muted-foreground">
              <span className="font-mono tabular-nums">{tr("serverV")}{serverVersion}</span>
              {serverVersion !== APP_VERSION && (
                <span className="font-mono text-[11px] tabular-nums">Web v{APP_VERSION}</span>
              )}
            </div>
          ) : (
            <span className="self-center font-mono text-[11px] tabular-nums text-muted-foreground">
              Web v{APP_VERSION}
            </span>
          ))}
      </main>
    </div>
  );
}
