import { useState } from "react";
import { ExternalLink, KeyRound, RefreshCw, ShieldAlert, ShieldCheck } from "lucide-react";
import { Card, SettingRow } from "../ui";
import { invokeTauri, invokeTauriStrict } from "../../lib/platform";

export interface MacPermissions {
  supported: boolean;
  screen_recording: boolean;
  accessibility: boolean;
}

export interface MacLocalSignStatus {
  supported: boolean;
  has_cert: boolean;
  app_signed: boolean;
  can_sign_app: boolean;
  app_path: string;
}

interface MacPermissionsCardProps {
  perms: MacPermissions;
  signStatus: MacLocalSignStatus | null;
  onRefresh: () => void;
  onRequestPerm: (kind: "screen" | "accessibility" | "both") => void;
  onSignStatusChange: (next: MacLocalSignStatus) => void;
}

export function MacPermissionsCard({
  perms,
  signStatus,
  onRefresh,
  onRequestPerm,
  onSignStatusChange,
}: MacPermissionsCardProps) {
  const [signing, setSigning] = useState(false);
  const [signMsg, setSignMsg] = useState("");
  const [signDone, setSignDone] = useState(false);

  const openSettings = async (kind: "screen" | "accessibility") => {
    await invokeTauri("open_macos_privacy_settings", { kind });
  };

  const handleSetupLocalSign = async () => {
    if (signing) return;
    setSigning(true);
    setSignDone(false);
    setSignMsg("正在生成/应用本机签名证书，若弹出系统密码或触控 ID 验证请确认…");
    try {
      const next = await invokeTauriStrict<MacLocalSignStatus>("setup_macos_local_sign");
      onSignStatusChange(next);
      setSignDone(true);
      setSignMsg("已完成本机固定签名。重启 XDesk 后确认一次录屏/辅助功能权限，后续自动更新将自动保留权限。");
    } catch (err) {
      setSignMsg(err instanceof Error ? err.message : String(err));
    } finally {
      setSigning(false);
    }
  };

  const allPermsReady = perms.screen_recording && perms.accessibility;

  return (
    <Card className="flex flex-col gap-4">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div className="flex items-center gap-2">
            <h2 className="text-[15px] font-semibold">macOS 系统权限</h2>
            <span
              className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11px] font-medium border ${
                allPermsReady
                  ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                  : "bg-warning-surface border-warning-border text-warning-text dark:bg-warning/15 dark:border-warning/30 dark:text-warning"
              }`}
            >
              {allPermsReady ? (
                <ShieldCheck className="w-3 h-3" />
              ) : (
                <ShieldAlert className="w-3 h-3" />
              )}
              {allPermsReady ? "权限完整" : "缺少受控权限"}
            </span>
          </div>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text mt-0.5">
            本机作为被控端采集屏幕并接收键鼠操作前，需授权屏幕录制与辅助功能
          </p>
        </div>
        <button
          type="button"
          onClick={onRefresh}
          className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded border border-light-border dark:border-dark-border text-[12px] font-medium hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
        >
          <RefreshCw className="w-3.5 h-3.5" />
          刷新状态
        </button>
      </header>

      <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
        <SettingRow
          title="屏幕录制（Screen Recording）"
          description="允许 ScreenCaptureKit 捕获桌面画面并硬件编码推流"
          control={
            <div className="flex items-center gap-2">
              <span
                className={`px-2 py-0.5 rounded text-[11px] font-medium ${
                  perms.screen_recording
                    ? "bg-emerald-surface text-emerald-text border border-emerald-border dark:bg-online/15 dark:border-online/30 dark:text-online"
                    : "bg-error-surface text-error-text border border-error-border dark:bg-hud-danger-bg dark:text-hud-danger dark:border-hud-danger/30"
                }`}
              >
                {perms.screen_recording ? "已授权" : "未授权"}
              </span>
              {!perms.screen_recording && (
                <button
                  type="button"
                  onClick={() => onRequestPerm("screen")}
                  className="px-2.5 py-1 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[12px] font-medium hover:opacity-90"
                >
                  请求授权
                </button>
              )}
              <button
                type="button"
                onClick={() => void openSettings("screen")}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded border border-light-border dark:border-dark-border text-[12px] hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
              >
                <ExternalLink className="w-3 h-3" />
                系统设置
              </button>
            </div>
          }
        />
        <SettingRow
          title="辅助功能（Accessibility）"
          description="允许将控制端的鼠标移动、点击与键盘按键注入本机"
          control={
            <div className="flex items-center gap-2">
              <span
                className={`px-2 py-0.5 rounded text-[11px] font-medium ${
                  perms.accessibility
                    ? "bg-emerald-surface text-emerald-text border border-emerald-border dark:bg-online/15 dark:border-online/30 dark:text-online"
                    : "bg-error-surface text-error-text border border-error-border dark:bg-hud-danger-bg dark:text-hud-danger dark:border-hud-danger/30"
                }`}
              >
                {perms.accessibility ? "已授权" : "未授权"}
              </span>
              {!perms.accessibility && (
                <button
                  type="button"
                  onClick={() => onRequestPerm("accessibility")}
                  className="px-2.5 py-1 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[12px] font-medium hover:opacity-90"
                >
                  请求授权
                </button>
              )}
              <button
                type="button"
                onClick={() => void openSettings("accessibility")}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded border border-light-border dark:border-dark-border text-[12px] hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
              >
                <ExternalLink className="w-3 h-3" />
                系统设置
              </button>
            </div>
          }
        />
        {signStatus?.supported && (
          <SettingRow
            title="固定本地签名（避免更新后权限失效）"
            description={
              signStatus.app_signed
                ? "已使用本机专属证书 \"XDesk Local Sign\" 签名，后续自动更新将自动沿用此签名"
                : !signStatus.can_sign_app
                  ? "当前为开发模式运行，安装正式版 XDesk.app 后可一键固定本机签名"
                  : "在本机生成并信任专属自签证书，之后自动更新不再重置录屏与辅助功能权限（首次需验证本机密码/触控 ID）"
            }
            control={
              <div className="flex items-center gap-2">
                <span
                  className={`px-2 py-0.5 rounded text-[11px] font-medium ${
                    signStatus.app_signed
                      ? "bg-emerald-surface text-emerald-text border border-emerald-border dark:bg-online/15 dark:border-online/30 dark:text-online"
                      : "bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text border border-light-border dark:border-dark-border"
                  }`}
                >
                  {signStatus.app_signed ? "已固定" : "未固定"}
                </span>
                {!signStatus.app_signed && signStatus.can_sign_app && (
                  <button
                    type="button"
                    disabled={signing}
                    onClick={() => void handleSetupLocalSign()}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[12px] font-medium hover:opacity-90 disabled:opacity-50"
                  >
                    <KeyRound className="w-3 h-3" />
                    {signing ? "签名中…" : signStatus.has_cert ? "重新签名" : "一键固定签名"}
                  </button>
                )}
              </div>
            }
          />
        )}
      </div>
      {signMsg && (
        <div className="flex flex-wrap items-center justify-between gap-2 animate-panel-enter">
          <p className="text-[12px] text-light-muted-text dark:text-dark-muted-text">
            {signMsg}
          </p>
          {signDone && (
            <button
              type="button"
              onClick={() => void invokeTauri("restart_app")}
              className="shrink-0 px-2.5 py-1 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[12px] font-medium hover:opacity-90"
            >
              立即重启 XDesk
            </button>
          )}
        </div>
      )}
    </Card>
  );
}
