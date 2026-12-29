import { AccountFeedback, type AccountMessage } from "./AccountFeedback";
import { ServerUpgradeSection } from "./ServerUpgradeSection";
import { tr } from "../../i18n/index.ts";
import React, { useEffect, useRef, useState } from "react";
import { Activity, ChevronDown, ChevronUp, KeyRound, Trash2, UserPlus } from "lucide-react";
import { Button, Card, Input, SettingRow, Switch } from "../ui";
import { useSettingsPanelActive } from "../SettingsTabs";
import { useSubmitLock } from "../../hooks/useSubmitLock";
import { passwordTooLong } from "../../lib/password";
import {
  adminCreateUser,
  adminDeleteUser,
  adminResetUserPassword,
  AdminSettings,
  fetchAdminSettings,
  fetchAdminUsers,
  patchAdminSettings,
  RelayProbeResult,
  testAdminRelay,
  User,
} from "../../lib/api";

interface AdminServerSectionProps {
  currentUserId: string;
  serverVersion?: string;
  onIceConfigUpdated?: () => void;
}

export function AdminServerSection({
  currentUserId,
  serverVersion,
  onIceConfigUpdated,
}: AdminServerSectionProps) {
  const [adminCfg, setAdminCfg] = useState<AdminSettings | null>(null);
  const [adminUsers, setAdminUsers] = useState<User[]>([]);
  const [adminMsg, setAdminMsg] = useState<AccountMessage | null>(null);

  // ICE / STUN / TURN draft
  const [publicHost, setPublicHost] = useState("");
  const [turnPublicPort, setTurnPublicPort] = useState("");
  const [stunUrl, setStunUrl] = useState("");
  const [turnUrl, setTurnUrl] = useState("");
  const [turnUser, setTurnUser] = useState("");
  const [turnPass, setTurnPass] = useState("");
  const [iceMsg, setIceMsg] = useState<AccountMessage | null>(null);
  const [relayExpanded, setRelayExpanded] = useState(false);
  const [probingRelay, setProbingRelay] = useState(false);
  const [relayProbe, setRelayProbe] = useState<RelayProbeResult | null>(null);

  // Admin create / reset / delete user
  const [newUsername, setNewUsername] = useState("");
  const [newUserPw, setNewUserPw] = useState("");
  const [userMsg, setUserMsg] = useState<AccountMessage | null>(null);
  const [resetUserId, setResetUserId] = useState<string | null>(null);
  const [resetPwDraft, setResetPwDraft] = useState("");
  const [confirmDeleteUserId, setConfirmDeleteUserId] = useState<string | null>(null);
  const [loadingAdmin, setLoadingAdmin] = useState(true);
  const loadedForUser = useRef<string>();
  const panelActive = useSettingsPanelActive();
  const userSubmit = useSubmitLock();
  const userActionsDisabled = loadingAdmin || userSubmit.pending;

  const [saving, setSaving] = useState(false);
  const relayDirty = adminCfg && (
    publicHost !== (adminCfg.public_host || "") || turnPublicPort !== (adminCfg.turn_public_port || "") ||
    stunUrl !== adminCfg.stun_url || turnUrl !== adminCfg.turn_url ||
    turnUser !== adminCfg.turn_user || turnPass !== adminCfg.turn_pass
  );

  const applyConfig = (adm: AdminSettings) => {
    setAdminCfg(adm);
    setPublicHost(adm.public_host || "");
    setTurnPublicPort(adm.turn_public_port || "");
    setStunUrl(adm.stun_url);
    setTurnUrl(adm.turn_url);
    setTurnUser(adm.turn_user);
    setTurnPass(adm.turn_pass);
    setRelayProbe(null);
  };

  const refreshUsers = async (signal: AbortSignal) => {
    try {
      const { users } = await fetchAdminUsers(signal);
      if (signal.aborted) return;
      setAdminUsers(users);
      setAdminCfg(prev => prev && { ...prev, total_users: users.length });
    } catch {
      if (!signal.aborted) setUserMsg({ kind: "error", text: () => tr("requestFailed") });
    }
  };

  useEffect(() => {
    if (!panelActive || loadedForUser.current === currentUserId) return;
    const controller = new AbortController();
    const { signal } = controller;
    setLoadingAdmin(true);
    const loadAdminData = async () => {
      try {
        const [adm, usrList] = await Promise.all([fetchAdminSettings(signal), fetchAdminUsers(signal)]);
        if (signal.aborted) return;
        applyConfig(adm);
        setAdminUsers(usrList.users);
        setAdminMsg(null);
        loadedForUser.current = currentUserId;
      } catch (err) {
        if (signal.aborted) return;
        setAdminMsg({ kind: "error", text: () => err instanceof Error ? err.message : tr("requestFailed") });
      } finally {
        if (!signal.aborted) setLoadingAdmin(false);
        controller.abort();
      }
    };
    void loadAdminData();
    return () => controller.abort();
  }, [currentUserId, panelActive]);

  const handleToggleRegistration = async (next: boolean) => {
    if (saving) return;
    setSaving(true);
    setAdminMsg(null);
    try {
      const updated = await patchAdminSettings({ registration_open: next });
      setAdminCfg(updated);
    } catch (err) {
      setAdminMsg({ kind: "error", text: () => err instanceof Error ? err.message : tr("saveFailed") });
    } finally {
      setSaving(false);
    }
  };

  const handleSaveIce = async (e: React.FormEvent) => {
    e.preventDefault();
    if (saving || probingRelay || !relayDirty) return;
    setSaving(true);
    setIceMsg(null);
    try {
      const updated = await patchAdminSettings({
        ...(adminCfg?.embedded_turn_enabled ? { public_host: publicHost, turn_public_port: turnPublicPort } : {}),
        stun_url: stunUrl,
        turn_url: turnUrl,
        turn_user: turnUser,
        turn_pass: turnPass,
      });
      applyConfig(updated);
      onIceConfigUpdated?.();
      setIceMsg({ kind: "success", text: () => tr("stunTurnSettingsApplied") });
    } catch (err) {
      setIceMsg({ kind: "error", text: () => err instanceof Error ? err.message : tr("saveFailed") });
    } finally {
      setSaving(false);
    }
  };

  const handleProbeRelay = async () => {
    if (saving || probingRelay || relayDirty) return;
    setRelayProbe(null);
    setProbingRelay(true);
    setIceMsg(null);
    try {
      const res = await testAdminRelay();
      setRelayProbe(res);
    } catch (err) {
      setIceMsg({ kind: "error", text: () => err instanceof Error ? err.message : tr("connectivityTestFailed") });
    } finally {
      setProbingRelay(false);
    }
  };

  const handleCreateUser = async (e: React.FormEvent) => {
    e.preventDefault();
    if (loadingAdmin) return;
    await userSubmit.run(async (signal) => {
      if (passwordTooLong(newUserPw)) {
        setUserMsg({ kind: "error", text: () => tr("passwordTooLong") });
        return;
      }
      setUserMsg(null);
      try {
        const { user } = await adminCreateUser(newUsername, newUserPw, signal);
        if (signal.aborted) return;
        setNewUsername("");
        setNewUserPw("");
        setAdminUsers(users => [...users, user]);
        setAdminCfg(cfg => cfg && { ...cfg, total_users: cfg.total_users + 1 });
        setUserMsg({ kind: "success", text: () => tr("accountCreated") });
      } catch (err) {
        if (!signal.aborted) setUserMsg({ kind: "error", text: () => err instanceof Error ? err.message : tr("couldNotCreateAccount") });
        return;
      }
      await refreshUsers(signal);
    });
  };

  const handleResetUserPw = async (targetId: string) => {
    if (resetPwDraft.length < 6) {
      setUserMsg({ kind: "error", text: () => tr("resetPasswordTooShort") });
      return;
    }
    if (passwordTooLong(resetPwDraft)) {
      setUserMsg({ kind: "error", text: () => tr("passwordTooLong") });
      return;
    }
    await userSubmit.run(async (signal) => {
      setUserMsg(null);
      try {
        await adminResetUserPassword(targetId, resetPwDraft, signal);
        if (signal.aborted) return;
        setResetUserId(null);
        setResetPwDraft("");
        setUserMsg({ kind: "success", text: () => tr("passwordReset") });
      } catch {
        if (!signal.aborted) setUserMsg({ kind: "error", text: () => tr("passwordResetFailed") });
      }
    });
  };

  const handleDeleteUser = async (targetId: string) => {
    await userSubmit.run(async (signal) => {
      setUserMsg(null);
      try {
        await adminDeleteUser(targetId, signal);
        if (signal.aborted) return;
        setConfirmDeleteUserId(null);
        setAdminUsers(users => users.filter(user => user.id !== targetId));
        setAdminCfg(cfg => cfg && { ...cfg, total_users: Math.max(0, cfg.total_users - 1) });
      } catch {
        if (!signal.aborted) setUserMsg({ kind: "error", text: () => tr("couldNotDeleteUser") });
        return;
      }
      await refreshUsers(signal);
    });
  };

  return (
    <>
      <div className="px-1 pt-2 text-[12px] font-medium text-muted-foreground">
        {tr("administration")}
      </div>
      <AccountFeedback message={adminMsg} />

      {(adminCfg || serverVersion) && (
        <Card className="flex flex-col gap-4">
          <header>
            <h2 className="text-[15px] font-semibold">{tr("serverSettings")}</h2>
            {adminCfg && <p className="text-[13px] text-muted-foreground">
              {tr("serverCounts", adminCfg.total_users, adminCfg.online_hosts, adminCfg.online_controllers)}
            </p>}
          </header>

          {adminCfg && <div className="border-t border-border">
            <SettingRow
              title={tr("allowPublicRegistration")}
              description={tr("registrationHelp")}
              control={
                <Switch
                  checked={adminCfg.registration_open}
                  disabled={saving || probingRelay}
                  onChange={handleToggleRegistration}
                  label={tr("allowPublicRegistration")}
                />
              }
            />
          </div>}

          {adminCfg && <div className="pt-3 border-t border-border flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="min-w-0">
                <div className="text-[14px] font-medium">{tr("builtInStunTurnRelay")}</div>
                <p className="text-[12px] font-mono text-muted-foreground break-all leading-snug">
                  {adminCfg.embedded_turn_enabled
                    ? tr("udpPorts", adminCfg.effective_stun_url || tr("unavailable"), adminCfg.turn_port_range || "—")
                    : tr("relayDisabled")}
                </p>
              </div>
              <Button variant="secondary" size="sm" onClick={() => setRelayExpanded((prev) => !prev)}>
                {relayExpanded ? (
                  <>
                    <ChevronUp className="w-3.5 h-3.5" />
                    {tr("collapse")}
                  </>
                ) : (
                  <>
                    <ChevronDown className="w-3.5 h-3.5" />
                    {tr("advancedSettings")}
                  </>
                )}
              </Button>
            </div>

            {relayExpanded && (
              <form
                onSubmit={handleSaveIce}
                onChange={() => { setIceMsg(null); setRelayProbe(null); }}
                className="pt-3 border-t border-border flex flex-col gap-3 animate-panel-enter"
              >
                <div className="rounded-lg border border-border bg-muted px-3.5 py-2.5 flex flex-col gap-1.5 text-[12px]">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <span className="text-muted-foreground shrink-0">{tr("activeStun")}</span>
                    <span className="font-mono text-card-foreground break-all text-right">
                      {adminCfg.effective_stun_url || tr("unavailable")}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <span className="text-muted-foreground shrink-0">{tr("activeTurn")}</span>
                    <span className="font-mono text-card-foreground break-all text-right">
                      {adminCfg.effective_turn_url || tr("unavailable")}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <span className="text-muted-foreground shrink-0">{tr("builtInRelayStatus")}</span>
                    <span className="font-mono text-card-foreground break-all text-right">
                      {(() => {
                        if (!adminCfg.embedded_turn_enabled) return tr("relayDisabled");
                        const internalPort = adminCfg.turn_port || "—";
                        const publicPort = (adminCfg.turn_public_port || "").trim();
                        const portText =
                          publicPort && publicPort !== internalPort
                            ? tr("localUdpPublic", internalPort, publicPort)
                            : `UDP ${internalPort}`;
                        return tr("relayPorts", portText, adminCfg.turn_port_range || "—", adminCfg.relay_ip ? " · Relay IP " + adminCfg.relay_ip : "");
                      })()}
                    </span>
                  </div>
                  {adminCfg.relay_ip &&
                    /^(10\.|127\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(adminCfg.relay_ip) && (
                      <p className="text-[11px] text-warning-text">
                        {tr("privateRelayWarning")}
                      </p>
                    )}
                </div>

                <fieldset disabled={saving || probingRelay} className="grid min-w-0 grid-cols-1 sm:grid-cols-2 gap-3">
                  {adminCfg.embedded_turn_enabled && <>
                  <label className="flex flex-col gap-1">
                    <span className="text-[12px] text-muted-foreground">
                      {tr("publicDomainIpOptional")}
                    </span>
                    <Input
                      type="text"
                      value={publicHost}
                      onChange={(e) => setPublicHost(e.target.value)}
                      placeholder={tr("publicHostPlaceholder")}
                      className="h-8 font-mono text-[12px]"
                    />
                  </label>
                  <label className="flex flex-col gap-1">
                    <span className="text-[12px] text-muted-foreground">
                      {tr("publicStunTurnPortOptional")}
                    </span>
                    <Input
                      type="text"
                      inputMode="numeric"
                      value={turnPublicPort}
                      onChange={(e) => setTurnPublicPort(e.target.value)}
                      placeholder={tr("relayPortPlaceholder")}
                      className="h-8 font-mono text-[12px]"
                    />
                  </label>
                  </>}
                  <label className="flex flex-col gap-1">
                    <span className="text-[12px] text-muted-foreground">
                      {tr("stunOverrideOptional")}
                    </span>
                    <Input
                      type="text"
                      value={stunUrl}
                      onChange={(e) => setStunUrl(e.target.value)}
                      placeholder={adminCfg.embedded_turn_enabled ? tr("stunPlaceholder") : "stun:example.com:3478"}
                      className="h-8 font-mono text-[12px]"
                    />
                  </label>
                  <label className="flex flex-col gap-1">
                    <span className="text-[12px] text-muted-foreground">
                      {tr("externalTurnAddressOptional")}
                    </span>
                    <Input
                      type="text"
                      value={turnUrl}
                      onChange={(e) => setTurnUrl(e.target.value)}
                      placeholder={adminCfg.embedded_turn_enabled ? tr("externalTurnPlaceholder") : "turns:example.com:5349"}
                      className="h-8 font-mono text-[12px]"
                    />
                  </label>
                  {turnUrl.trim() !== "" && (
                    <>
                      <label className="flex flex-col gap-1">
                        <span className="text-[12px] text-muted-foreground">
                          {tr("externalTurnUsername")}
                        </span>
                        <Input
                          type="text"
                          value={turnUser}
                          onChange={(e) => setTurnUser(e.target.value)}
                          className="h-8 font-mono text-[12px]"
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[12px] text-muted-foreground">
                          {tr("externalTurnSecret")}
                        </span>
                        <Input
                          type="password"
                          value={turnPass}
                          onChange={(e) => setTurnPass(e.target.value)}
                          className="h-8 font-mono text-[12px]"
                        />
                      </label>
                    </>
                  )}
                </fieldset>

                <p className="text-[12px] text-muted-foreground">
                  {tr(adminCfg.embedded_turn_enabled ? "relayPortHelp" : "relayDisabledHelp")}
                </p>
                <p role="status" className="secondary-text">{tr(relayDirty ? "relaySaveBeforeProbe" : "relayProbeHelp")}</p>

                {relayProbe && (
                  <div className="min-w-0 rounded-lg border border-border bg-muted px-3.5 py-2.5 flex flex-col gap-1 text-[12px] font-mono animate-panel-enter [overflow-wrap:anywhere] [&_span]:min-w-0">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-muted-foreground">{tr("stunTest")}</span>
                      <span className={relayProbe.stun_ok ? "text-emerald-text" : "text-error-text"}>
                        {relayProbe.stun_ok ? tr("reachableMs", relayProbe.stun_rtt_ms) : relayProbe.stun_error || tr("unreachable")}
                      </span>
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-muted-foreground">{tr("turnTest")}</span>
                      <span className={relayProbe.turn_ok ? "text-emerald-text" : "text-error-text"}>
                        {relayProbe.turn_ok ? tr("reachableMs", relayProbe.turn_rtt_ms) : relayProbe.turn_error || tr("unreachable")}
                      </span>
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-muted-foreground">{tr("dnsRelayIp")}</span>
                      <span
                        className={
                          relayProbe.relay_ip_private
                            ? "text-warning-text"
                            : "text-card-foreground "
                        }
                      >
                        {relayProbe.resolved_ip || "—"} / {relayProbe.relay_ip || "—"}
                        {relayProbe.relay_ip_private ? tr("privateAddress") : ""}
                      </span>
                    </div>
                  </div>
                )}

                <div className="flex flex-wrap items-center justify-between gap-3">
                  <AccountFeedback message={iceMsg} />
                  <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
                    <Button variant="secondary" size="sm" disabled={saving || probingRelay || !!relayDirty || !(adminCfg.effective_stun_url || adminCfg.effective_turn_url)}
                      onClick={() => void handleProbeRelay()}>
                      <Activity className={`w-3.5 h-3.5 ${probingRelay ? "animate-pulse" : ""}`} />
                      {probingRelay ? tr("testing") : tr("testConnectivity")}
                    </Button>
                    <Button type="submit" variant="primary" size="sm" disabled={saving || probingRelay || !relayDirty}>
                      {tr("saveRelaySettings")}
                    </Button>
                  </div>
                </div>
              </form>
            )}
          </div>}
          {serverVersion && <ServerUpgradeSection key={serverVersion} serverVersion={serverVersion} />}
        </Card>
      )}

      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="text-[15px] font-semibold">{tr("users")}</h2>
          <p className="text-[13px] text-muted-foreground">
            {tr("userManagementHelp")}
          </p>
        </header>

        <form onSubmit={handleCreateUser} aria-busy={userSubmit.pending} className="grid grid-cols-1 sm:grid-cols-3 gap-3 items-end">
          <label className="flex flex-col gap-1">
            <span className="text-[12px] text-muted-foreground">{tr("newUsername")}</span>
            <Input
              type="text"
              required
              minLength={2}
              value={newUsername}
              readOnly={userSubmit.pending}
              onChange={(e) => setNewUsername(e.target.value)}
              placeholder={tr("atLeast2Characters")}
            />
          </label>
          <label className="flex flex-col gap-1">
            <span className="text-[12px] text-muted-foreground">{tr("initialPassword")}</span>
            <Input
              type="password"
              required
              minLength={6}
              value={newUserPw}
              readOnly={userSubmit.pending}
              onChange={(e) => setNewUserPw(e.target.value)}
              placeholder={tr("atLeast6Characters")}
            />
          </label>
          <Button type="submit" variant="primary" size="md" disabled={userActionsDisabled}>
            <UserPlus className="w-4 h-4" />
            {tr("createUser")}
          </Button>
        </form>

        <AccountFeedback message={userMsg} />

        <div className="divide-y divide-border border-t border-border">
          {adminUsers.map((u) => (
            <div key={u.id} className="py-3 flex flex-wrap items-center justify-between gap-3">
              <div className="flex min-w-0 items-center gap-2">
                <span className="truncate text-[13px] font-medium" data-tip={u.username} data-tip-truncate>{u.username}</span>
                {u.is_admin && (
                  <span className="shrink-0 px-2 py-0.5 rounded-full bg-muted border border-border text-[11px]">
                    {tr("admin")}
                  </span>
                )}
              </div>

              <div className={`flex min-w-0 max-w-full items-center gap-1.5 ${resetUserId === u.id ? "" : "flex-wrap"}`}>
                {resetUserId === u.id ? (
                  <>
                    <Input
                      type="password"
                      aria-label={tr("newPassword6Characters")}
                      value={resetPwDraft}
                      readOnly={userSubmit.pending}
                      onChange={(e) => setResetPwDraft(e.target.value)}
                      placeholder={tr("newPassword6Characters")}
                      className="h-7 w-40 min-w-0 max-w-full px-2 py-0 text-[12px]"
                    />
                    <Button variant="primary" size="xs" disabled={userActionsDisabled} onClick={() => void handleResetUserPw(u.id)}>
                      {tr("confirm")}
                    </Button>
                    <Button
                      variant="ghost"
                      size="xs"
                      disabled={userActionsDisabled}
                      onClick={() => {
                        setUserMsg(null);
                        setResetUserId(null);
                        setResetPwDraft("");
                      }}
                    >
                      {tr("cancel")}
                    </Button>
                  </>
                ) : (
                  <>
                    <Button
                      variant="secondary"
                      size="xs"
                      disabled={userActionsDisabled}
                      onClick={() => {
                        setConfirmDeleteUserId(null);
                        setUserMsg(null);
                        setResetUserId(u.id);
                        setResetPwDraft("");
                      }}
                    >
                      <KeyRound className="w-3.5 h-3.5" />
                      {tr("resetPassword")}
                    </Button>
                    {u.id !== currentUserId &&
                      (confirmDeleteUserId === u.id ? (
                        <>
                          <Button variant="danger" size="xs" disabled={userActionsDisabled} onClick={() => void handleDeleteUser(u.id)}>
                            {tr("confirmDeletion")}
                          </Button>
                          <Button variant="ghost" size="xs" disabled={userActionsDisabled} onClick={() => setConfirmDeleteUserId(null)}>
                            {tr("cancel")}
                          </Button>
                        </>
                      ) : (
                        <Button
                          variant="danger-secondary"
                          size="xs"
                          disabled={userActionsDisabled}
                          onClick={() => setConfirmDeleteUserId(u.id)}
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                          {tr("delete")}
                        </Button>
                      ))}
                  </>
                )}
              </div>
            </div>
          ))}
        </div>
      </Card>
    </>
  );
}
