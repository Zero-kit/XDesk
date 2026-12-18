import React from "react";
import { Switch } from "../ui";
import { AdminSettings } from "../../lib/api";

interface SetupNetworkStepProps {
  adminCfg: AdminSettings | null;
  publicHost: string;
  turnPublicPort: string;
  closeRegAfterSetup: boolean;
  saving: boolean;
  error: string;
  onPublicHostChange: (v: string) => void;
  onTurnPortChange: (v: string) => void;
  onCloseRegChange: (v: boolean) => void;
  onSkip: () => void;
  onSubmit: (e: React.FormEvent) => void;
}

export function SetupNetworkStep({
  adminCfg,
  publicHost,
  turnPublicPort,
  closeRegAfterSetup,
  saving,
  error,
  onPublicHostChange,
  onTurnPortChange,
  onCloseRegChange,
  onSkip,
  onSubmit,
}: SetupNetworkStepProps) {
  const isPrivateRelay = Boolean(
    adminCfg?.relay_ip &&
      /^(10\.|127\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(adminCfg.relay_ip),
  );

  return (
    <form key="step-2" className="flex flex-col gap-4 animate-page-enter" onSubmit={onSubmit}>
      {adminCfg && (
        <div className="rounded-lg border border-light-border dark:border-dark-border bg-light-surface-subtle dark:bg-dark-surface-subtle px-3.5 py-2.5 flex flex-col gap-1.5 text-[12px]">
          <div className="flex items-start justify-between gap-2">
            <span className="text-light-muted-text dark:text-dark-muted-text shrink-0">自动识别 TURN</span>
            <span className="font-mono text-light-on-surface dark:text-dark-on-surface break-all text-right">
              {adminCfg.effective_turn_url || "—"}
            </span>
          </div>
          {adminCfg.relay_ip && (
            <div className="flex items-start justify-between gap-2">
              <span className="text-light-muted-text dark:text-dark-muted-text shrink-0">Relay IP</span>
              <span className="font-mono text-light-on-surface dark:text-dark-on-surface break-all text-right">
                {adminCfg.relay_ip} · UDP {adminCfg.turn_port_range || "49152-49252"}
              </span>
            </div>
          )}
          {isPrivateRelay && (
            <p className="text-[11px] text-warning-text dark:text-warning pt-0.5">
              当前 Relay IP 为内网地址，若需公网中继请在下方填写公网域名或 IP。
            </p>
          )}
        </div>
      )}

      <label className="flex flex-col gap-1.5">
        <span className="text-[12px] font-medium text-light-on-surface dark:text-dark-on-surface">
          公网域名 / IP（可选）
        </span>
        <input
          type="text"
          value={publicHost}
          onChange={(e) => onPublicHostChange(e.target.value)}
          placeholder="已自动识别，支持域名 / DDNS 或公网 IP"
          className="w-full px-3 py-2 rounded bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border font-mono text-[12px] focus:outline-none focus:ring-2 focus:ring-light-primary dark:focus:ring-dark-primary"
        />
      </label>

      <label className="flex flex-col gap-1.5">
        <span className="text-[12px] font-medium text-light-on-surface dark:text-dark-on-surface">
          对外 STUN / TURN 端口（可选）
        </span>
        <input
          type="text"
          inputMode="numeric"
          value={turnPublicPort}
          onChange={(e) => onTurnPortChange(e.target.value)}
          placeholder="直连映射可留空；若套用 443 反代请填 Docker 映射的 UDP 端口"
          className="w-full px-3 py-2 rounded bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border font-mono text-[12px] focus:outline-none focus:ring-2 focus:ring-light-primary dark:focus:ring-dark-primary"
        />
      </label>

      <div className="flex items-center justify-between gap-3 py-1">
        <div className="flex flex-col gap-0.5">
          <span className="text-[13px] font-medium text-light-on-surface dark:text-dark-on-surface">
            完成后关闭公开注册（推荐）
          </span>
          <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text">
            关闭后仅管理员可在后台手动添加成员账号
          </span>
        </div>
        <Switch
          checked={closeRegAfterSetup}
          onChange={onCloseRegChange}
          label="完成后关闭公开注册"
        />
      </div>

      {error && (
        <div className="px-3 py-2 rounded bg-error/10 border border-error/30 text-error text-[12px] animate-panel-enter">
          {error}
        </div>
      )}

      <div className="flex items-center gap-2.5 pt-1">
        <button
          type="button"
          disabled={saving}
          onClick={onSkip}
          className="px-3.5 py-2.5 rounded border border-light-border dark:border-dark-border text-[13px] font-medium text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle active:scale-[0.98] disabled:opacity-60"
        >
          跳过
        </button>
        <button
          type="submit"
          disabled={saving}
          className="flex-1 inline-flex items-center justify-center gap-1.5 px-4 py-2.5 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[14px] font-medium hover:opacity-90 active:scale-[0.99] disabled:opacity-60"
        >
          {saving ? "保存中..." : "完成初始化并进入"}
        </button>
      </div>
    </form>
  );
}
