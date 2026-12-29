import { displayVersion } from "../lib/semver";
import { SecondFactor } from "../components/account/SecondFactor";
import { SignOutButton, type SignOutHost } from "../components/account/SignOutButton";
import { SettingsPanel, SettingsRoot, SettingsTabs } from "../components/SettingsTabs";
import { AccountFeedback, type AccountMessage } from "../components/account/AccountFeedback";
import { tr, locale } from "../i18n/index.ts";
import type { DesktopInfo } from "../lib/deviceOs";
import { sessionActivity, sessionIdentity } from "../lib/sessionDisplay";
import { useIsomorphicLayoutEffect } from "../hooks/useIsomorphicLayoutEffect";
import { useVisiblePoll } from "../hooks/useVisiblePoll";
import { useSubmitLock } from "../hooks/useSubmitLock";
import { passwordError } from "../lib/password";
import React, { useCallback, useEffect, useState } from "react";
import { LogOut, Trash2 } from "lucide-react";
import { UpdateChannelSettings } from "../components/account/UpdateChannelSettings";
import { ABOUT_HEADING_ID, AboutSection } from "../components/account/AboutSection";
import { AdminServerSection } from "../components/account/AdminServerSection";
import { Button, Card, Input, DisclosureRow } from "../components/ui";
import { changePassword, deleteSession, fetchSessions, type HealthInfo, SessionInfo, User } from "../lib/api";
import { getClientMode, getServerBaseUrl, getDesktopInfo } from "../lib/platform";

interface AccountPageProps {
  aboutRequest?: number;
  user: User;
  health?: HealthInfo | null;
  onIceConfigUpdated?: () => void;
  onLogout: () => void;
  signOutHost?: SignOutHost;
}

export function AccountPage({ aboutRequest, user, health, onIceConfigUpdated, onLogout, signOutHost }: AccountPageProps) {
  const serverVersion = displayVersion(health?.version);
  const [tab, setTab] = useState("account");
  useIsomorphicLayoutEffect(() => {
    if (!aboutRequest) return;
    setTab("account");
    const frame = requestAnimationFrame(() => {
      const heading = document.getElementById(ABOUT_HEADING_ID);
      heading?.focus({ preventScroll: true });
      heading?.scrollIntoView({ block: "start" });
    });
    return () => cancelAnimationFrame(frame);
  }, [aboutRequest]);
  const [now, setNow] = useState(Date.now);

  const [sessions, setSessions] = useState<SessionInfo[]>();
  const [sessionLoadError, setSessionLoadError] = useState<AccountMessage | null>(null);
  const [currentSid, setCurrentSid] = useState("");
  const [localDesktop, setLocalDesktop] = useState<DesktopInfo | null>(null);
  const mode = getClientMode();
  const [confirmKickSessionId, setConfirmKickSessionId] = useState<string | null>(null);
  const [sessionMsg, setSessionMsg] = useState<AccountMessage | null>(null);

  // Self password change
  const [curPw, setCurPw] = useState("");
  const [newPw, setNewPw] = useState("");
  const [pwMsg, setPwMsg] = useState<AccountMessage | null>(null);
  const passwordSubmit = useSubmitLock();
  const sessionSubmit = useSubmitLock();

  useEffect(() => {
    if (tab !== "sessions" || mode !== "desktop" || localDesktop) return;
    void getDesktopInfo()
      .then((info) => {
        if (info?.os) setLocalDesktop(info);
      })
      .catch(() => {});
  }, [mode, tab, localDesktop]);

  const [revision, refreshSessions] = useState(0);
  const loadSessions = useCallback(async (signal: AbortSignal) => {
    try {
      const s = await fetchSessions(signal);
      if (signal.aborted) return;
      if (!Array.isArray(s.sessions)) throw new Error(tr("requestFailed"));
      setNow(Date.now());
      setSessions(s.sessions);
      setCurrentSid(s.current_session_id);
      setSessionLoadError(null);
    } catch (err) {
      if (signal.aborted) return;
      setSessionLoadError({ kind: "error", text: () => err instanceof Error ? err.message : tr("requestFailed") });
    }
  }, [user.id, revision]);
  useVisiblePoll(tab === "sessions", 60_000, loadSessions);

  const handlePasswordSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    await passwordSubmit.run(async (signal) => {
      const issue = passwordError(newPw, true);
      if (issue) {
        setPwMsg({ kind: "error", text: () => tr(issue) });
        return;
      }
      setPwMsg(null);
      try {
        await changePassword(curPw, newPw, signal);
        if (signal.aborted) return;
        setCurPw("");
        setNewPw("");
        setPwMsg({ kind: "success", text: () => tr("passwordUpdated") });
      } catch (err) {
        if (!signal.aborted) setPwMsg({ kind: "error", text: () => err instanceof Error ? err.message : tr("changeFailed") });
      }
    });
  };

  const handleKick = async (id: string) => {
    await sessionSubmit.run(async (signal) => {
      setConfirmKickSessionId(null);
      setSessionMsg(null);
      try {
        await deleteSession(id, signal);
        if (signal.aborted) return;
        if (id === currentSid) {
          onLogout();
          return;
        }
        refreshSessions(n => n + 1);
      } catch (err) {
        if (!signal.aborted) setSessionMsg({ kind: "error", text: () => err instanceof Error ? err.message : tr("requestFailed") });
      }
    });
  };

  return (
    <SettingsRoot value={tab} onValueChange={setTab} className="settings-page">
      <SettingsTabs label={tr("accountSecurity")} sections={[
        ["account", tr("accountAndUpdates")], ["sessions", tr("sessionsAndSecurity")],
        ...(user.is_admin ? [["server", tr("serverConfiguration")]] as const : []),
      ]} />
      <SettingsPanel value="account">
      {/* Account Summary */}
      <Card className="flex flex-wrap items-center justify-between gap-4">
        <div className="flex min-w-0 max-w-full items-center gap-3">
          <span aria-hidden="true" className="grid size-10 shrink-0 place-items-center rounded-full border border-border bg-muted font-semibold">
            {Array.from(user.username.trim())[0]?.toLocaleUpperCase(locale())}
          </span>
          <div className="flex min-w-0 flex-col gap-1 [overflow-wrap:anywhere]">
            <div className="flex items-center gap-2">
              <h2 className="min-w-0 text-[16px] font-semibold">{user.username}</h2>
              {user.is_admin && (
                <span className="shrink-0 px-2 py-0.5 rounded-full bg-muted border border-border text-[11px] font-medium">
                  {tr("admin")}
                </span>
              )}
            </div>
            <p className="text-[12px] font-mono text-muted-foreground">
              {tr("selfHostedServer")}{getServerBaseUrl()}
              {serverVersion ? ` · v${serverVersion}` : ""}
            </p>
          </div>
        </div>

        <SignOutButton variant="secondary" size="md" host={signOutHost} onSignOut={onLogout} className="hover:bg-error-surface hover:text-error-text dark:hover:bg-hud-danger-bg dark:hover:text-hud-danger">
          <LogOut className="w-4 h-4" />
          {tr("signOut")}
        </SignOutButton>
      </Card>

      <UpdateChannelSettings />

      <AboutSection health={health} />
      </SettingsPanel>

      <SettingsPanel value="sessions">
      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="section-title">{tr("changePassword")}</h2>
        </header>
        <form onSubmit={handlePasswordSubmit} aria-busy={passwordSubmit.pending} className="grid grid-cols-1 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] gap-3 items-end">
          <label className="flex flex-col gap-1">
            <span className="text-[12px] text-muted-foreground">{tr("currentPassword")}</span>
            <Input type="password" required readOnly={passwordSubmit.pending} value={curPw} onChange={(e) => setCurPw(e.target.value)} />
          </label>
          <label className="flex flex-col gap-1">
            <span className="text-[12px] text-muted-foreground">{tr("newPasswordAtLeast15Characters")}</span>
            <Input type="password" required readOnly={passwordSubmit.pending} value={newPw} onChange={(e) => setNewPw(e.target.value)} />
          </label>
          <Button type="submit" variant="primary" size="md" disabled={passwordSubmit.pending}>
            {tr("updatePassword")}
          </Button>
        </form>
        <AccountFeedback message={pwMsg} />
        <SecondFactor />
      </Card>

      {/* Active Sessions */}
      <Card className="flex flex-col gap-3">
        <header>
          <h2 className="section-title">{tr("signedInSessions")}</h2>
          <p className="text-[13px] text-muted-foreground">
            {tr("sessionHelp")}
          </p>
        </header>
        <AccountFeedback message={sessionMsg} />
        {sessionLoadError ? (
          <div className="flex flex-wrap items-center justify-between gap-2">
            <AccountFeedback message={sessionLoadError} />
            <Button size="sm" onClick={() => {
              setSessionLoadError(null);
              refreshSessions(n => n + 1);
            }}>{tr("retry")}</Button>
          </div>
        ) : !sessions?.length && (
          <p role="status" className="secondary-text">{tr(sessions ? "noSignedInSessions" : "loadingSessions")}</p>
        )}
        <div aria-busy={sessionSubmit.pending} className="divide-y divide-border border-t border-border empty:hidden">
          {sessions?.map((s) => {
            const { title, client } = sessionIdentity(s.device_name, s.user_agent, s.id === currentSid ? localDesktop : null);
            return (
              <div key={s.id} className="py-3 flex flex-wrap items-center justify-between gap-3">
                <div className="min-w-0 flex-1 basis-52">
                  <div className="text-[13px] font-medium flex items-center gap-2">
                    <span className="truncate" data-tip={title} data-tip-truncate>
                      {title}
                    </span>
                    {s.id === currentSid && (
                      <span className="shrink-0 px-2 py-0.5 rounded-full bg-emerald-surface border border-emerald-border text-emerald-text text-[11px]">
                        {tr("currentSession")}
                      </span>
                    )}
                  </div>
                  <details className="group mt-1 text-xs text-muted-foreground">
                    <DisclosureRow>
                      <span className="[overflow-wrap:anywhere]">{client && `${client} · `}{sessionActivity(s.last_seen_at, now)}</span>
                    </DisclosureRow>
                    <p className="mt-1 break-all select-text">{s.user_agent}</p>
                    {!!s.last_seen_at && <p>{tr("lastSeen")} {new Date(s.last_seen_at * 1000).toLocaleString(locale())}</p>}
                  </details>
                </div>
                {s.id === currentSid && mode === "desktop" ? (
                  <SignOutButton variant="danger-secondary" disabled={sessionSubmit.pending} host={signOutHost}
                    onSignOut={() => void handleKick(s.id)}>
                    <Trash2 className="w-3.5 h-3.5" />
                    {tr("signOutLabel")}
                  </SignOutButton>
                ) : s.id === currentSid && confirmKickSessionId === s.id ? (
                  <div className="shrink-0 flex items-center gap-1.5">
                    <Button
                      variant="danger"
                      size="sm"
                      disabled={sessionSubmit.pending}
                      onClick={() => void handleKick(s.id)}
                    >
                      {tr("confirmSignOut")}
                    </Button>
                    <Button variant="ghost" size="sm" onClick={() => setConfirmKickSessionId(null)}>
                      {tr("cancel")}
                    </Button>
                  </div>
                ) : (
                  <Button
                    variant="danger-secondary"
                    size="sm"
                    disabled={sessionSubmit.pending}
                    onClick={() => {
                      if (s.id === currentSid) {
                        setConfirmKickSessionId(s.id);
                        return;
                      }
                      void handleKick(s.id);
                    }}
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                    {tr("signOutLabel")}
                  </Button>
                )}
              </div>
            );
          })}
        </div>
      </Card>
      </SettingsPanel>
      {user.is_admin && <SettingsPanel value="server">
        <AdminServerSection currentUserId={user.id} serverVersion={health?.version} onIceConfigUpdated={onIceConfigUpdated} />
      </SettingsPanel>}
    </SettingsRoot>
  );
}
