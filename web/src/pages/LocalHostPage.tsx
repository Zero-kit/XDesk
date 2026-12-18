import { useCallback, useEffect, useState } from "react";
import { ClipboardCopy, ExternalLink, FolderOpen, RefreshCw, ShieldAlert, ShieldCheck } from "lucide-react";
import { Card, SegmentedControl, SettingRow, Switch } from "../components/ui";
import { getServerBaseUrl, invokeTauri } from "../lib/platform";
import { LocalHostConfig } from "../lib/prefs";
import { APP_VERSION } from "../lib/updater";

interface LocalHostPageProps {
  config: LocalHostConfig;
  onChange: (next: LocalHostConfig) => void;
}

interface MacPermissions {
  supported: boolean;
  screen_recording: boolean;
  accessibility: boolean;
}

export function LocalHostPage({ config, onChange }: LocalHostPageProps) {
  const windowsHost = /windows/i.test(navigator.userAgent);
  const [perms, setPerms] = useState<MacPermissions | null>(null);
  const [diagMsg, setDiagMsg] = useState("");

  const refreshPerms = useCallback(async () => {
    const res = await invokeTauri<MacPermissions>("get_macos_permissions");
    if (res) {
      setPerms(res);
    }
  }, []);

  useEffect(() => {
    void refreshPerms();
    const onFocus = () => {
      void refreshPerms();
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [refreshPerms]);

  const requestPerm = async (kind: "screen" | "accessibility" | "both") => {
    const res = await invokeTauri<MacPermissions>("request_macos_permission", { kind });
    if (res) {
      setPerms(res);
    }
  };

  const openSettings = async (kind: "screen" | "accessibility") => {
    await invokeTauri("open_macos_privacy_settings", { kind });
  };

  const update = <K extends keyof LocalHostConfig>(key: K, val: LocalHostConfig[K]) => {
    onChange({ ...config, [key]: val });
    if (
      key === "allow_remote_control" &&
      val === true &&
      perms?.supported &&
      (!perms.screen_recording || !perms.accessibility)
    ) {
      void requestPerm("both");
    }
  };

  const allPermsReady = perms ? perms.screen_recording && perms.accessibility : true;

  return (
    <div className="max-w-[920px] mx-auto flex flex-col gap-4">
      {perms?.supported && (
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
              onClick={() => void refreshPerms()}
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
                      onClick={() => void requestPerm("screen")}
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
                      onClick={() => void requestPerm("accessibility")}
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
          </div>
        </Card>
      )}

      {/* Card 1: 被控安全与无人值守 */}
      <Card className="flex flex-col gap-4">
        <header className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="text-[15px] font-semibold">被控安全与无人值守</h2>
            <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
              配置本机作为被控端运行时的单向隔离权限与系统级守护状态
            </p>
          </div>
          <span
            role="status"
            className={`shrink-0 inline-flex items-center gap-1.5 px-2.5 py-0.5 rounded-full border text-[12px] font-medium ${
              config.allow_remote_control
                ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/15 dark:border-online/30 dark:text-online"
                : "bg-light-surface-subtle dark:bg-dark-surface-subtle border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text"
            }`}
          >
            <span
              className={`w-2 h-2 rounded-full ${
                config.allow_remote_control ? "bg-online" : "bg-light-muted-text dark:bg-dark-muted-text"
              }`}
            />
            {config.allow_remote_control ? "被控服务运行中" : "单向隔离（已暂停）"}
          </span>
        </header>

        <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
          <SettingRow
            title="允许同账号控制本设备"
            description="默认开启，关闭即单向隔离（本机仍可正常主动控制其他设备）"
            control={
              <Switch
                checked={config.allow_remote_control}
                onChange={(v) => update("allow_remote_control", v)}
                label="允许同账号控制本设备"
              />
            }
          />
          <SettingRow
            title="开机自启守护服务"
            description="登录系统时自动在后台启动 XDesk（macOS LaunchAgent / Windows 启动项）"
            control={
              <Switch
                checked={config.auto_start}
                onChange={(v) => update("auto_start", v)}
                label="开机自启守护服务"
              />
            }
          />
          <SettingRow
            title="断开连接后自动锁屏"
            description="远端会话结束时立即锁定本机桌面，防止无人值守隐私泄露"
            control={
              <Switch
                checked={config.lock_on_disconnect}
                onChange={(v) => update("lock_on_disconnect", v)}
                label="断开连接后自动锁屏"
              />
            }
          />
        </div>
      </Card>

      {/* Card 2: 显示与隐私 */}
      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="text-[15px] font-semibold">显示与隐私</h2>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
            控制无显示器主机虚拟显示与被控期间物理屏幕隐私
          </p>
        </header>

        <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
          <SettingRow
            title="无显示器时自动启用虚拟屏"
            description="息屏或未插显示器时自动创建匹配客户端分辨率的高刷虚拟屏"
            control={
              <Switch
                checked={config.virtual_display}
                onChange={(v) => update("virtual_display", v)}
                label="无显示器时自动启用虚拟屏"
              />
            }
          />
          {config.virtual_display && (
            <SettingRow
              title="虚拟屏默认分辨率"
              description="支持 1080p / 2K / 4K / 21:9（已开启 120Hz 与 HiDPI，也可在系统设置→显示器里微调）"
              control={
                <SegmentedControl
                  ariaLabel="虚拟屏默认分辨率"
                  value={config.virtual_display_res}
                  onChange={(v) => update("virtual_display_res", v)}
                  options={[
                    { value: "1920x1080", label: "1080p", mono: true },
                    { value: "2560x1440", label: "2K", mono: true },
                    { value: "3840x2160", label: "4K", mono: true },
                    { value: "3440x1440", label: "21:9", mono: true },
                  ]}
                />
              }
            />
          )}
          <SettingRow
            title="被控时静音本机扬声器"
            description="最后一个连接断开后恢复原静音状态。屏幕仍可见，Linux 需要 pactl。"
            control={
              <Switch
                checked={config.privacy_screen}
                onChange={(v) => update("privacy_screen", v)}
                label="被控时静音本机扬声器"
              />
            }
          />
        </div>
      </Card>

      {/* Card 3: 底层硬件 */}
      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="text-[15px] font-semibold">底层硬件</h2>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
            {windowsHost ? "设置本机编码偏好与远端输入方式" : "设置远端输入方式"}
          </p>
        </header>

        <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
          {windowsHost && (
            <SettingRow
              wideControl
              title="视频编码偏好"
              description={config.encoder === "native"
                ? "视频仅使用 Windows 原生 GPU 硬编，系统声音通过 WASAPI 采集，无需 FFmpeg。"
                : "自动模式优先使用 Windows 原生 GPU 硬编，失败后尝试 FFmpeg 硬编。选择厂商可调整硬编优先级。更改后会重启被控服务。"}
              control={
                <SegmentedControl
                  ariaLabel="视频编码偏好"
                  value={config.encoder === "videotoolbox" ? "auto" : config.encoder}
                  onChange={(v) => update("encoder", v)}
                  options={[
                    { value: "auto", label: "自动" },
                    { value: "amf", label: "AMD AMF" },
                    { value: "nvenc", label: "NVIDIA NVENC" },
                    { value: "qsv", label: "Intel QSV" },
                    { value: "native", label: "仅原生硬编" },
                  ]}
                />
              }
            />
          )}
          <SettingRow
            title="输入注入方式"
            description="常规游戏使用 SendInput / CGEvent；虚拟或硬件 HID 驱动模式开发中"
            control={
              <SegmentedControl
                ariaLabel="输入注入方式"
                value={config.input_injection}
                onChange={(v) => update("input_injection", v)}
                options={[
                  { value: "sendinput", label: "SendInput（默认）" },
                  { value: "virtual_hid", label: "虚拟 HID 驱动", disabled: true },
                  { value: "hardware_hid", label: "硬件 HID", disabled: true },
                ]}
              />
            }
          />
        </div>
      </Card>

      {/* Card 4: 日志与故障诊断 */}
      <Card className="flex flex-col gap-4">
        <header className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="text-[15px] font-semibold">日志与故障诊断</h2>
            <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
              遇到黑屏、硬编回退或权限异常时，可快速查看 host.log 或复制诊断摘要
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => {
                void invokeTauri<string>("open_log_dir").then((dir) => {
                  if (dir) {
                    setDiagMsg(`已打开 ${dir}`);
                    window.setTimeout(() => setDiagMsg(""), 3000);
                  }
                });
              }}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded border border-light-border dark:border-dark-border text-[12px] font-medium hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle active:scale-[0.98]"
            >
              <FolderOpen className="w-3.5 h-3.5" />
              打开日志目录
            </button>
            <button
              type="button"
              onClick={() => {
                void (async () => {
                  const [devInfo, recentLog] = await Promise.all([
                    invokeTauri<{ hostname: string; os: string; arch: string }>("get_device_info"),
                    invokeTauri<string>("read_recent_host_log", { maxLines: 60 }),
                  ]);
                  const report = [
                    `XDesk v${APP_VERSION}`,
                    `Server: ${getServerBaseUrl()}`,
                    `Host: ${devInfo ? `${devInfo.hostname} (${devInfo.os}/${devInfo.arch})` : navigator.userAgent}`,
                    `Config: encoder=${config.encoder}, allow_remote=${config.allow_remote_control}, virtual_display=${config.virtual_display}`,
                    "--- host.log (tail 60) ---",
                    recentLog || "(empty)",
                  ].join("\n");
                  try {
                    await navigator.clipboard.writeText(report);
                    setDiagMsg("已复制诊断信息到剪贴板");
                  } catch {
                    setDiagMsg("复制失败，请点击「打开日志目录」直接查看 host.log");
                  }
                  window.setTimeout(() => setDiagMsg(""), 3000);
                })();
              }}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary text-[12px] font-medium hover:opacity-90 active:scale-[0.98]"
            >
              <ClipboardCopy className="w-3.5 h-3.5" />
              复制诊断信息
            </button>
          </div>
        </header>
        {diagMsg && (
          <p className="text-[12px] font-mono text-light-muted-text dark:text-dark-muted-text animate-panel-enter">
            {diagMsg}
          </p>
        )}
      </Card>
    </div>
  );
}
