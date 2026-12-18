import React, { useEffect, useState } from "react";
import { LogOut, Trash2 } from "lucide-react";
import { AdminServerSection } from "../components/account/AdminServerSection";
import { Card } from "../components/ui";
import {
  changePassword,
  deleteSession,
  fetchSessions,
  SessionInfo,
  User,
} from "../lib/api";
import { getClientMode, getServerBaseUrl, invokeTauri } from "../lib/platform";

interface AccountPageProps {
  user: User;
  serverVersion?: string;
  onIceConfigUpdated?: () => void;
  onLogout: () => void;
}

export function AccountPage({ user, serverVersion, onIceConfigUpdated, onLogout }: AccountPageProps) {
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [currentSid, setCurrentSid] = useState("");
  const [desktopLabel, setDesktopLabel] = useState("");
  const mode = getClientMode();
  const [confirmKickSessionId, setConfirmKickSessionId] = useState<string | null>(null);

  // Self password change
  const [curPw, setCurPw] = useState("");
  const [newPw, setNewPw] = useState("");
  const [pwMsg, setPwMsg] = useState("");

  const loadSessions = async () => {
    try {
      if (mode === "desktop") {
        const info = await invokeTauri<{ hostname: string; os: string; arch: string }>("get_device_info");
        if (info?.hostname) {
          setDesktopLabel(`${info.hostname} · ${info.os} (${info.arch})`);
        }
      }
      const s = await fetchSessions();
      setSessions(s.sessions);
      setCurrentSid(s.current_session_id);
    } catch {
      // ignore
    }
  };

  useEffect(() => {
    void loadSessions();
  }, [user.id]);

  const handlePasswordSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setPwMsg("");
    try {
      await changePassword(curPw, newPw);
      setCurPw("");
      setNewPw("");
      setPwMsg("密码已更新");
    } catch (err) {
      setPwMsg(err instanceof Error ? err.message : "修改失败");
    }
  };

  const handleKick = async (id: string) => {
    try {
      await deleteSession(id);
      if (id === currentSid) {
        onLogout();
        return;
      }
      await loadSessions();
    } catch {
      // ignore
    }
  };

  return (
    <div className="max-w-[920px] mx-auto flex flex-col gap-4">
      {/* Account Summary */}
      <Card className="flex flex-wrap items-center justify-between gap-4">
        <div className="flex flex-col gap-1">
          <div className="flex items-center gap-2">
            <h2 className="text-[16px] font-semibold">{user.username}</h2>
            {user.is_admin && (
              <span className="px-2 py-0.5 rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[11px] font-medium">
                管理员
              </span>
            )}
          </div>
          <p className="text-[12px] font-mono text-light-muted-text dark:text-dark-muted-text">
            自建服务端：{getServerBaseUrl()}
            {serverVersion ? ` · v${serverVersion}` : ""}
          </p>
        </div>

        <button
          type="button"
          onClick={onLogout}
          className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded border border-light-border dark:border-dark-border text-[13px] font-medium hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle active:scale-[0.98] transition-colors"
        >
          <LogOut className="w-4 h-4" />
          退出当前账号
        </button>
      </Card>

      {user.is_admin && (
        <AdminServerSection currentUserId={user.id} onIceConfigUpdated={onIceConfigUpdated} />
      )}

      {/* Password Change */}
      {user.is_admin && (
        <div className="px-1 pt-2 text-[12px] font-medium text-light-muted-text dark:text-dark-muted-text">
          个人账号与会话
        </div>
      )}
      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="text-[15px] font-semibold">修改登录密码</h2>
        </header>
        <form onSubmit={handlePasswordSubmit} className="grid grid-cols-1 sm:grid-cols-3 gap-3 items-end">
          <label className="flex flex-col gap-1">
            <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">当前密码</span>
            <input
              type="password"
              required
              value={curPw}
              onChange={(e) => setCurPw(e.target.value)}
              className="px-3 py-2 rounded border border-light-border dark:border-dark-border bg-transparent text-[13px]"
            />
          </label>
          <label className="flex flex-col gap-1">
            <span className="text-[12px] text-light-muted-text dark:text-dark-muted-text">新密码（至少 6 位）</span>
            <input
              type="password"
              required
              minLength={6}
              value={newPw}
              onChange={(e) => setNewPw(e.target.value)}
              className="px-3 py-2 rounded border border-light-border dark:border-dark-border bg-transparent text-[13px]"
            />
          </label>
          <button
            type="submit"
            className="px-4 py-2 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[13px] font-medium hover:opacity-90 active:scale-[0.98]"
          >
            更新密码
          </button>
        </form>
        {pwMsg && <p className="text-[12px] text-light-muted-text dark:text-dark-muted-text">{pwMsg}</p>}
      </Card>

      {/* Active Sessions */}
      <Card className="flex flex-col gap-3">
        <header>
          <h2 className="text-[15px] font-semibold">已登录会话</h2>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
            可随时注销闲置或公共设备上的登录凭证
          </p>
        </header>
        <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
          {sessions.map((s) => (
            <div key={s.id} className="py-3 flex items-center justify-between gap-3">
              <div className="min-w-0">
                <div className="text-[13px] font-medium flex items-center gap-2">
                  <span>{s.device_name || "未知设备"}</span>
                  {s.id === currentSid && (
                    <span className="px-2 py-0.5 rounded-full bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online text-[11px]">
                      当前会话
                    </span>
                  )}
                </div>
                <div
                  className="text-[12px] text-light-muted-text dark:text-dark-muted-text truncate"
                  title={
                    s.id === currentSid && mode === "desktop" && desktopLabel && s.user_agent.startsWith("Mozilla/")
                      ? desktopLabel
                      : s.user_agent
                  }
                >
                  {s.id === currentSid && mode === "desktop" && desktopLabel && s.user_agent.startsWith("Mozilla/")
                    ? desktopLabel
                    : s.user_agent}
                </div>
              </div>
              {s.id === currentSid && confirmKickSessionId === s.id ? (
                <div className="shrink-0 flex items-center gap-1.5">
                  <button
                    type="button"
                    onClick={() => {
                      setConfirmKickSessionId(null);
                      void handleKick(s.id);
                    }}
                    className="px-2.5 py-1 rounded bg-error/10 border border-error/30 text-error text-[12px] font-medium"
                  >
                    确认退出
                  </button>
                  <button
                    type="button"
                    onClick={() => setConfirmKickSessionId(null)}
                    className="px-2 py-1 text-[12px] text-light-muted-text"
                  >
                    取消
                  </button>
                </div>
              ) : (
                <button
                  type="button"
                  onClick={() => {
                    if (s.id === currentSid) {
                      setConfirmKickSessionId(s.id);
                      return;
                    }
                    void handleKick(s.id);
                  }}
                  className="shrink-0 inline-flex items-center gap-1 px-2.5 py-1 rounded border border-light-border dark:border-dark-border text-[12px] text-error hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                  下线
                </button>
              )}
            </div>
          ))}
        </div>
      </Card>
    </div>
  );
}
