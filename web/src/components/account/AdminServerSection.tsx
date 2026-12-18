import React, { useEffect, useState } from "react";
import { Activity, ChevronDown, ChevronUp, KeyRound, Trash2, UserPlus } from "lucide-react";
import { Card, SettingRow, Switch } from "../ui";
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
  onIceConfigUpdated?: () => void;
}

export function AdminServerSection({
  currentUserId,
  onIceConfigUpdated,
}: AdminServerSectionProps) {
  const [adminCfg, setAdminCfg] = useState<AdminSettings | null>(null);
  const [adminUsers, setAdminUsers] = useState<User[]>([]);

  // ICE / STUN / TURN draft
  const [publicHost, setPublicHost] = useState("");
  const [turnPublicPort, setTurnPublicPort] = useState("");
  const [stunUrl, setStunUrl] = useState("");
  const [turnUrl, setTurnUrl] = useState("");
  const [turnUser, setTurnUser] = useState("");
  const [turnPass, setTurnPass] = useState("");
  const [iceMsg, setIceMsg] = useState("");
  const [relayExpanded, setRelayExpanded] = useState(false);
  const [probingRelay, setProbingRelay] = useState(false);
  const [relayProbe, setRelayProbe] = useState<RelayProbeResult | null>(null);

  // Admin create / reset / delete user
  const [newUsername, setNewUsername] = useState("");
  const [newUserPw, setNewUserPw] = useState("");
  const [userMsg, setUserMsg] = useState("");
  const [resetUserId, setResetUserId] = useState<string | null>(null);
  const [resetPwDraft, setResetPwDraft] = useState("");
  const [confirmDeleteUserId, setConfirmDeleteUserId] = useState<string | null>(null);

  const loadAdminData = async () => {
    try {
      const [adm, usrList] = await Promise.all([fetchAdminSettings(), fetchAdminUsers()]);
      setAdminCfg(adm);
      setPublicHost(adm.public_host || "");
      setTurnPublicPort(adm.turn_public_port || "");
      setStunUrl(adm.stun_url);
      setTurnUrl(adm.turn_url);
      setTurnUser(adm.turn_user);
      setTurnPass(adm.turn_pass);
      setAdminUsers(usrList.users);
    } catch {
      // ignore
    }
  };

  useEffect(() => {
    void loadAdminData();
  }, [currentUserId]);

  const handleToggleRegistration = async (next: boolean) => {
    try {
      const updated = await patchAdminSettings({ registration_open: next });
      setAdminCfg(updated);
    } catch {
      // ignore
    }
  };

  const handleSaveIce = async (e: React.FormEvent) => {
    e.preventDefault();
    setIceMsg("");
    try {
      const updated = await patchAdminSettings({
        public_host: publicHost,
        turn_public_port: turnPublicPort,
        stun_url: stunUrl,
        turn_url: turnUrl,
        turn_user: turnUser,
        turn_pass: turnPass,
      });
      setAdminCfg(updated);
      setPublicHost(updated.public_host || "");
      setTurnPublicPort(updated.turn_public_port || "");
      onIceConfigUpdated?.();
      setRelayProbe(null);
      setIceMsg("STUN / TURN 中继配置已实时生效");
    } catch (err) {
      setIceMsg(err instanceof Error ? err.message : "保存失败");
    }
  };

  const handleProbeRelay = async () => {
    if (probingRelay) return;
    setProbingRelay(true);
    setIceMsg("");
    try {
      const res = await testAdminRelay();
      setRelayProbe(res);
    } catch (err) {
      setIceMsg(err instanceof Error ? err.message : "连通性检测失败");
    } finally {
      setProbingRelay(false);
    }
  };

  const handleCreateUser = async (e: React.FormEvent) => {
    e.preventDefault();
    setUserMsg("");
    try {
      await adminCreateUser(newUsername, newUserPw);
      setNewUsername("");
      setNewUserPw("");
      setUserMsg("账号创建成功");
      await loadAdminData();
    } catch (err) {
      setUserMsg(err instanceof Error ? err.message : "创建失败");
    }
  };

  const handleResetUserPw = async (targetId: string) => {
    if (resetPwDraft.length < 6) {
      setUserMsg("重置密码至少需要 6 位");
      return;
    }
    try {
      await adminResetUserPassword(targetId, resetPwDraft);
      setResetUserId(null);
      setResetPwDraft("");
      setUserMsg("已重置该用户密码");
    } catch {
      setUserMsg("重置密码失败");
    }
  };

  const handleDeleteUser = async (targetId: string) => {
    setConfirmDeleteUserId(null);
    try {
      await adminDeleteUser(targetId);
      await loadAdminData();
    } catch {
      setUserMsg("删除用户失败");
    }
  };

  return (
    <>
      <div className="px-1 pt-2 text-[12px] font-medium text-light-muted-text dark:text-dark-muted-text">
        管理员配置
      </div>

      {adminCfg && (
        <Card className="flex flex-col gap-4">
          <header>
            <h2 className="text-[15px] font-semibold">服务端全局配置</h2>
            <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
              当前注册用户 {adminCfg.total_users} 人 · 在线被控端 {adminCfg.online_hosts} 台 · 在线控制端{" "}
              {adminCfg.online_controllers} 个
            </p>
          </header>

          <div className="border-t border-light-border dark:border-dark-border">
            <SettingRow
              title="开放新用户注册"
              description="自建完成后建议关闭，改由下方「用户管理」手动添加成员账号"
              control={
                <Switch
                  checked={adminCfg.registration_open}
                  onChange={handleToggleRegistration}
                  label="开放新用户注册"
                />
              }
            />
          </div>

          <div className="pt-3 border-t border-light-border dark:border-dark-border flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="min-w-0">
                <div className="text-[14px] font-medium">STUN / TURN 内置中继</div>
                <p className="text-[12px] font-mono text-light-muted-text dark:text-dark-muted-text break-all leading-snug">
                  {`${adminCfg.effective_stun_url || "自动跟随服务端地址"} · 端口段 UDP ${adminCfg.turn_port_range || "49152-49252"}`}
                </p>
              </div>
              <button
                type="button"
                onClick={() => setRelayExpanded((prev) => !prev)}
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded border border-light-border dark:border-dark-border text-[12px] font-medium hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
              >
                {relayExpanded ? (
                  <>
                    <ChevronUp className="w-3.5 h-3.5" />
                    收起
                  </>
                ) : (
                  <>
                    <ChevronDown className="w-3.5 h-3.5" />
                    高级配置
                  </>
                )}
              </button>
            </div>

            {relayExpanded && (
              <form
                onSubmit={handleSaveIce}
                className="pt-3 border-t border-light-border dark:border-dark-border flex flex-col gap-3 animate-panel-enter"
              >
                <div className="rounded-lg border border-light-border dark:border-dark-border bg-light-surface-subtle dark:bg-dark-surface-subtle px-3.5 py-2.5 flex flex-col gap-1.5 text-[12px]">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <span className="text-light-muted-text dark:text-dark-muted-text shrink-0">当前生效 STUN</span>
                    <span className="font-mono text-light-on-surface dark:text-dark-on-surface break-all text-right">
                      {adminCfg.effective_stun_url || "自动跟随客户端连接地址"}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <span className="text-light-muted-text dark:text-dark-muted-text shrink-0">当前生效 TURN</span>
                    <span className="font-mono text-light-on-surface dark:text-dark-on-surface break-all text-right">
                      {adminCfg.effective_turn_url || "自动跟随客户端连接地址"}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <span className="text-light-muted-text dark:text-dark-muted-text shrink-0">内置中继状态</span>
                    <span className="font-mono text-light-on-surface dark:text-dark-on-surface break-all text-right">
                      {(() => {
                        const internalPort = adminCfg.turn_port || "8080";
                        const publicPort = (adminCfg.turn_public_port || "").trim();
                        const portText =
                          publicPort && publicPort !== internalPort
                            ? `内部 UDP ${internalPort} → 对外 ${publicPort}`
                            : `UDP ${internalPort}`;
                        return `${portText} · 中继端口段 ${adminCfg.turn_port_range || "49152-49252"}${adminCfg.relay_ip ? " · Relay IP " + adminCfg.relay_ip : ""}`;
                      })()}
                    </span>
                  </div>
                  {adminCfg.relay_ip &&
                    /^(10\.|127\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(adminCfg.relay_ip) && (
                      <p className="text-[11px] text-warning-text dark:text-warning">
                        当前 Relay IP 为内网地址，异地/公网设备若走 TURN 中继将无法连通；请在下方填写「公网域名 / IP」并保存（支持域名/DDNS 或公网 IP）。
                      </p>
                    )}
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <label className="flex flex-col gap-1">
                    <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
                      公网域名 / IP（可选）
                    </span>
                    <input
                      type="text"
                      value={publicHost}
                      onChange={(e) => setPublicHost(e.target.value)}
                      placeholder="留空自动跟随访问地址，首次注册自动识别"
                      className="px-3 py-1.5 rounded border border-light-border dark:border-dark-border bg-transparent font-mono text-[12px]"
                    />
                  </label>
                  <label className="flex flex-col gap-1">
                    <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
                      对外 STUN / TURN 端口（可选）
                    </span>
                    <input
                      type="text"
                      inputMode="numeric"
                      value={turnPublicPort}
                      onChange={(e) => setTurnPublicPort(e.target.value)}
                      placeholder="留空跟随客户端端口（反代时填映射 UDP 端口）"
                      className="px-3 py-1.5 rounded border border-light-border dark:border-dark-border bg-transparent font-mono text-[12px]"
                    />
                  </label>
                  <label className="flex flex-col gap-1">
                    <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
                      STUN 地址覆盖（可选）
                    </span>
                    <input
                      type="text"
                      value={stunUrl}
                      onChange={(e) => setStunUrl(e.target.value)}
                      placeholder="留空自动跟随客户端连接地址"
                      className="px-3 py-1.5 rounded border border-light-border dark:border-dark-border bg-transparent font-mono text-[12px]"
                    />
                  </label>
                  <label className="flex flex-col gap-1">
                    <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
                      外部 TURN 地址（可选）
                    </span>
                    <input
                      type="text"
                      value={turnUrl}
                      onChange={(e) => setTurnUrl(e.target.value)}
                      placeholder="留空自动使用本机内置中继；独立部署中继时填写"
                      className="px-3 py-1.5 rounded border border-light-border dark:border-dark-border bg-transparent font-mono text-[12px]"
                    />
                  </label>
                  {turnUrl.trim() !== "" && (
                    <>
                      <label className="flex flex-col gap-1">
                        <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
                          外部 TURN 用户名
                        </span>
                        <input
                          type="text"
                          value={turnUser}
                          onChange={(e) => setTurnUser(e.target.value)}
                          className="px-3 py-1.5 rounded border border-light-border dark:border-dark-border bg-transparent font-mono text-[12px]"
                        />
                      </label>
                      <label className="flex flex-col gap-1">
                        <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
                          外部 TURN 密钥
                        </span>
                        <input
                          type="password"
                          value={turnPass}
                          onChange={(e) => setTurnPass(e.target.value)}
                          className="px-3 py-1.5 rounded border border-light-border dark:border-dark-border bg-transparent font-mono text-[12px]"
                        />
                      </label>
                    </>
                  )}
                </div>

                <p className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
                  默认与 HTTP 共用同端口（TCP+UDP），Docker 改外层映射端口时如两侧一致则免配置；仅当套用 Nginx 443 反代或单独映射 UDP 端口时，在此填写对外 STUN/TURN 端口即可（仍自动下发内置凭证）。
                </p>

                {relayProbe && (
                  <div className="rounded-lg border border-light-border dark:border-dark-border bg-light-surface-subtle dark:bg-dark-surface-subtle px-3.5 py-2.5 flex flex-col gap-1 text-[12px] font-mono animate-panel-enter">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-light-muted-text dark:text-dark-muted-text">STUN 探测</span>
                      <span className={relayProbe.stun_ok ? "text-emerald-text dark:text-online" : "text-error"}>
                        {relayProbe.stun_ok ? `可达 · ${relayProbe.stun_rtt_ms}ms` : relayProbe.stun_error || "不可达"}
                      </span>
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-light-muted-text dark:text-dark-muted-text">TURN 探测</span>
                      <span className={relayProbe.turn_ok ? "text-emerald-text dark:text-online" : "text-error"}>
                        {relayProbe.turn_ok ? `可达 · ${relayProbe.turn_rtt_ms}ms` : relayProbe.turn_error || "不可达"}
                      </span>
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-light-muted-text dark:text-dark-muted-text">域名解析 / Relay IP</span>
                      <span
                        className={
                          relayProbe.relay_ip_private
                            ? "text-warning-text dark:text-warning"
                            : "text-light-on-surface dark:text-dark-on-surface"
                        }
                      >
                        {relayProbe.resolved_ip || "—"} / {relayProbe.relay_ip || "—"}
                        {relayProbe.relay_ip_private ? "（内网地址）" : ""}
                      </span>
                    </div>
                  </div>
                )}

                <div className="flex flex-wrap items-center justify-between gap-3">
                  <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">{iceMsg}</span>
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      disabled={probingRelay}
                      onClick={() => void handleProbeRelay()}
                      className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded border border-light-border dark:border-dark-border text-[13px] font-medium hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle active:scale-[0.98] disabled:opacity-60"
                    >
                      <Activity className={`w-3.5 h-3.5 ${probingRelay ? "animate-pulse" : ""}`} />
                      {probingRelay ? "检测中..." : "检测连通性"}
                    </button>
                    <button
                      type="submit"
                      className="px-4 py-1.5 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[13px] font-medium hover:opacity-90 active:scale-[0.98]"
                    >
                      保存中继配置
                    </button>
                  </div>
                </div>
              </form>
            )}
          </div>
        </Card>
      )}

      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="text-[15px] font-semibold">用户管理</h2>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
            关闭开放注册后，可在此为家人或常用设备手动创建账号与重置密码
          </p>
        </header>

        <form onSubmit={handleCreateUser} className="grid grid-cols-1 sm:grid-cols-3 gap-3 items-end">
          <label className="flex flex-col gap-1">
            <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">新用户名</span>
            <input
              type="text"
              required
              minLength={2}
              value={newUsername}
              onChange={(e) => setNewUsername(e.target.value)}
              placeholder="至少 2 位字符"
              className="px-3 py-1.5 rounded border border-light-border dark:border-dark-border bg-transparent text-[13px]"
            />
          </label>
          <label className="flex flex-col gap-1">
            <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">初始密码</span>
            <input
              type="password"
              required
              minLength={6}
              value={newUserPw}
              onChange={(e) => setNewUserPw(e.target.value)}
              placeholder="至少 6 位"
              className="px-3 py-1.5 rounded border border-light-border dark:border-dark-border bg-transparent text-[13px]"
            />
          </label>
          <button
            type="submit"
            className="inline-flex items-center justify-center gap-1.5 px-4 py-1.5 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[13px] font-medium hover:opacity-90 active:scale-[0.98]"
          >
            <UserPlus className="w-4 h-4" />
            创建用户
          </button>
        </form>

        {userMsg && <p className="text-[12px] text-light-muted-text dark:text-dark-muted-text">{userMsg}</p>}

        <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
          {adminUsers.map((u) => (
            <div key={u.id} className="py-3 flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-2">
                <span className="text-[13px] font-medium">{u.username}</span>
                {u.is_admin && (
                  <span className="px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[11px]">
                    管理员
                  </span>
                )}
              </div>

              <div className="flex items-center gap-2">
                {resetUserId === u.id ? (
                  <>
                    <input
                      type="password"
                      value={resetPwDraft}
                      onChange={(e) => setResetPwDraft(e.target.value)}
                      placeholder="新密码（≥6位）"
                      className="px-2.5 py-1 rounded border border-light-border dark:border-dark-border bg-transparent text-[12px] w-32"
                    />
                    <button
                      type="button"
                      onClick={() => void handleResetUserPw(u.id)}
                      className="px-2.5 py-1 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[12px]"
                    >
                      确认
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setResetUserId(null);
                        setResetPwDraft("");
                      }}
                      className="px-2 py-1 text-[12px] text-light-muted-text"
                    >
                      取消
                    </button>
                  </>
                ) : (
                  <>
                    <button
                      type="button"
                      onClick={() => {
                        setConfirmDeleteUserId(null);
                        setResetUserId(u.id);
                        setResetPwDraft("");
                      }}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded border border-light-border dark:border-dark-border text-[12px] hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                    >
                      <KeyRound className="w-3.5 h-3.5" />
                      改密
                    </button>
                    {u.id !== currentUserId &&
                      (confirmDeleteUserId === u.id ? (
                        <>
                          <button
                            type="button"
                            onClick={() => void handleDeleteUser(u.id)}
                            className="px-2.5 py-1 rounded bg-error/10 border border-error/30 text-error text-[12px] font-medium"
                          >
                            确认删除
                          </button>
                          <button
                            type="button"
                            onClick={() => setConfirmDeleteUserId(null)}
                            className="px-2 py-1 text-[12px] text-light-muted-text"
                          >
                            取消
                          </button>
                        </>
                      ) : (
                        <button
                          type="button"
                          onClick={() => setConfirmDeleteUserId(u.id)}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded border border-light-border dark:border-dark-border text-[12px] text-error hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                          删除
                        </button>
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
