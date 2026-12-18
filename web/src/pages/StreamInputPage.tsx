import { Card, SegmentedControl, SettingRow, Switch } from "../components/ui";
import { ClientMode } from "../lib/platform";
import { ControllerPreferences } from "../lib/prefs";

interface StreamInputPageProps {
  mode: ClientMode;
  prefs: ControllerPreferences;
  onChange: (next: ControllerPreferences) => void;
}

export function StreamInputPage({ mode, prefs, onChange }: StreamInputPageProps) {
  const update = <K extends keyof ControllerPreferences>(key: K, val: ControllerPreferences[K]) => {
    onChange({ ...prefs, [key]: val });
  };

  return (
    <div className="max-w-[920px] mx-auto flex flex-col gap-4">
      {/* Card 1: 画质与编码默认 */}
      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="text-[15px] font-semibold">画质与编码默认</h2>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
            作为主控端连接远端主机时的默认视频流参数
          </p>
        </header>

        <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
          <SettingRow
            title="连接模式"
            description="默认自动优先直连（QUIC / WebRTC P2P），失败后兜底中继；也可强制指定 TURN 或 WS 中转"
            control={
              <SegmentedControl
                ariaLabel="连接模式"
                value={prefs.transportMode}
                onChange={(v) => update("transportMode", v)}
                options={[
                  { value: "auto", label: "自动" },
                  { value: "turn", label: "TURN 中继" },
                  { value: "ws-relay", label: "WS 中转" },
                ]}
              />
            }
          />
          <SettingRow
            title="画质预设"
            control={
              <SegmentedControl
                ariaLabel="画质预设"
                value={prefs.quality}
                onChange={(v) => update("quality", v)}
                options={[
                  { value: "eco", label: "省流" },
                  { value: "balanced", label: "均衡" },
                  { value: "original", label: "原画" },
                ]}
              />
            }
          />
          <SettingRow
            title="网络自适应码率（ABR）"
            description="持续丢包或高延迟时自动降低画质档位，网络稳定后自动回升至所选上限"
            control={
              <Switch
                checked={prefs.abrEnabled}
                onChange={(v) => update("abrEnabled", v)}
                label="网络自适应码率"
              />
            }
          />
          <SettingRow
            title="帧率上限"
            control={
              <SegmentedControl
                ariaLabel="帧率上限"
                value={prefs.fpsCap}
                onChange={(v) => update("fpsCap", v)}
                options={
                  mode === "desktop"
                    ? [
                        { value: 60, label: "60 FPS", mono: true },
                        { value: 120, label: "120 FPS", mono: true },
                        { value: 144, label: "144 FPS", mono: true },
                      ]
                    : [
                        { value: 60, label: "60 FPS", mono: true },
                        { value: 120, label: "120 FPS", mono: true },
                      ]
                }
              />
            }
          />
          <SettingRow
            title="编码偏好"
            description="已支持 H.265 / H.264；AV1 为硬编试验（支持 QUIC 与 WS 中转，不支持的显卡自动回退）"
            control={
              <SegmentedControl
                ariaLabel="编码偏好"
                value={prefs.codec}
                onChange={(v) => update("codec", v)}
                options={
                  mode === "desktop"
                    ? [
                        { value: "auto", label: "自动" },
                        { value: "av1", label: "AV1", mono: true },
                        { value: "h265", label: "H.265", mono: true },
                        { value: "h264", label: "H.264", mono: true },
                      ]
                    : [
                        { value: "auto", label: "自动" },
                        { value: "av1", label: "AV1", mono: true },
                        { value: "h265", label: "H.265", mono: true },
                        { value: "h264", label: "H.264", mono: true },
                      ]
                }
              />
            }
          />
          <SettingRow
            title="色度采样"
            description="当前编码管线使用 4:2:0 (NV12)，4:4:4 暂未接入"
            control={
              <SegmentedControl
                ariaLabel="色度采样"
                value={prefs.chroma}
                onChange={(v) => update("chroma", v)}
                options={[
                  { value: "420", label: "4:2:0 游戏", mono: true },
                  { value: "444", label: "4:4:4 (待支持)", mono: true, disabled: true },
                ]}
              />
            }
          />
        </div>
      </Card>

      {/* Card 2: Strictly separated by Desktop vs Web capabilities */}
      {mode === "desktop" ? (
        <Card className="flex flex-col gap-4">
          <header>
            <h2 className="text-[15px] font-semibold">智能鼠标与原生输入（桌面端）</h2>
            <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
              桌面端独占底层输入通道，实现 UU 同款 3D 视角无感自动切换与 1:1 追踪
            </p>
          </header>

          <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
            <SettingRow
              title="智能鼠标模式"
              control={
                <SegmentedControl
                  ariaLabel="智能鼠标模式"
                  value={prefs.smartMouseMode}
                  onChange={(v) => update("smartMouseMode", v)}
                  options={[
                    { value: "auto", label: "自动（推荐）" },
                    { value: "relative", label: "强制相对" },
                    { value: "absolute", label: "强制绝对" },
                  ]}
                />
              }
            />
            <SettingRow
              title="原生 Raw Input"
              description="绕过本地系统鼠标加速，1:1 FPS 跟手追踪"
              control={
                <Switch
                  checked={prefs.nativeRawInput}
                  onChange={(v) => update("nativeRawInput", v)}
                  label="原生 Raw Input"
                />
              }
            />
            <SettingRow
              title="高回报率微聚合"
              description="合并 1000Hz+ 鼠标微小位移防抖动"
              control={
                <SegmentedControl
                  ariaLabel="高回报率微聚合"
                  value={prefs.pollingAggregationMs}
                  onChange={(v) => update("pollingAggregationMs", v)}
                  options={[
                    { value: 2, label: "2ms", mono: true },
                    { value: 3, label: "3ms", mono: true },
                    { value: 4, label: "4ms", mono: true },
                  ]}
                />
              }
            />
            <SettingRow
              title="退出锁定自动对齐光标"
              description="退出 3D 视角时自动同步本地与远端光标坐标"
              control={
                <Switch
                  checked={prefs.autoAlignCursor}
                  onChange={(v) => update("autoAlignCursor", v)}
                  label="退出锁定自动对齐光标"
                />
              }
            />
            <SettingRow
              title="跨平台 Cmd / Ctrl 互换"
              description="Mac 控 Windows 时办公推荐自动互换，玩游戏可切为不互换"
              control={
                <SegmentedControl
                  ariaLabel="跨平台 Cmd / Ctrl 互换"
                  value={prefs.cmdCtrlSwap}
                  onChange={(v) => update("cmdCtrlSwap", v)}
                  options={[
                    { value: "auto", label: "自动" },
                    { value: "on", label: "互换" },
                    { value: "off", label: "不互换" },
                  ]}
                />
              }
            />
          </div>
        </Card>
      ) : (
        <Card className="flex flex-col gap-4">
          <header>
            <h2 className="text-[15px] font-semibold">浏览器鼠标与快捷键</h2>
            <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
              基于现代浏览器 Pointer Lock 与 Keyboard Lock API 实现低延迟视角控制
            </p>
          </header>

          <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
            <SettingRow
              title="智能鼠标模式"
              description="与客户端一致：跟随被控端 3D 视角自动切换相对/绝对鼠标（退出锁定全自动；若浏览器拦截首次锁定，点击画面一次即锁定）"
              control={
                <SegmentedControl
                  ariaLabel="智能鼠标模式"
                  value={prefs.smartMouseMode}
                  onChange={(v) => update("smartMouseMode", v)}
                  options={[
                    { value: "auto", label: "自动（推荐）" },
                    { value: "relative", label: "强制相对" },
                    { value: "absolute", label: "强制绝对" },
                  ]}
                />
              }
            />
            <SettingRow
              title="原始位移采集（unadjustedMovement）"
              description="屏蔽浏览器与系统指针加速，保证视角移动线性一致"
              control={
                <Switch
                  checked={prefs.unadjustedMovement}
                  onChange={(v) => update("unadjustedMovement", v)}
                  label="原始位移采集"
                />
              }
            />
            <SettingRow
              title="全屏键盘接管（Keyboard Lock）"
              description="全屏时将 Tab / Esc / Win 键直接透传给远端主机"
              control={
                <Switch
                  checked={prefs.keyboardLock}
                  onChange={(v) => update("keyboardLock", v)}
                  label="全屏键盘接管"
                />
              }
            />
            <SettingRow
              title="跨平台 Cmd / Ctrl 互换"
              description="Mac 控 Windows 时办公推荐自动互换，玩游戏可切为不互换"
              control={
                <SegmentedControl
                  ariaLabel="跨平台 Cmd / Ctrl 互换"
                  value={prefs.cmdCtrlSwap}
                  onChange={(v) => update("cmdCtrlSwap", v)}
                  options={[
                    { value: "auto", label: "自动" },
                    { value: "on", label: "互换" },
                    { value: "off", label: "不互换" },
                  ]}
                />
              }
            />
          </div>
        </Card>
      )}

      {/* Card 3: 声音与剪贴板 */}
      <Card className="flex flex-col gap-4">
        <header>
          <h2 className="text-[15px] font-semibold">声音与剪贴板</h2>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text">
            同账号默认双向允许，仅在控制端控制是否开启同步
          </p>
        </header>

        <div className="divide-y divide-light-border dark:divide-dark-border border-t border-light-border dark:border-dark-border">
          <SettingRow
            title="默认开启远端声音"
            description="连接建立后自动播放被控端系统音频（Opus 低延迟通道）"
            control={
              <Switch
                checked={prefs.defaultAudioOn}
                onChange={(v) => update("defaultAudioOn", v)}
                label="默认开启远端声音"
              />
            }
          />
          <SettingRow
            title={mode === "desktop" ? "双向剪贴板自动同步" : "浏览器剪贴板同步"}
            description={mode === "desktop" ? "新连接生效。远控窗口在前台时接收远端文本，按 Ctrl+V 或点击「同步剪贴板」发送本地文本。" : "支持纯文本同步"}
            control={
              mode === "desktop" ? (
                <SegmentedControl
                  ariaLabel="双向剪贴板自动同步"
                  value={prefs.desktopClipboardMode}
                  onChange={(v) => update("desktopClipboardMode", v)}
                  options={[
                    { value: "text_only", label: "仅文本" },
                    { value: "text_image", label: "文本+图片" },
                    { value: "off", label: "关闭" },
                  ]}
                />
              ) : (
                <SegmentedControl
                  ariaLabel="浏览器剪贴板同步"
                  value={prefs.webClipboardMode}
                  onChange={(v) => update("webClipboardMode", v)}
                  options={[
                    { value: "auto_focus", label: "聚焦/粘贴自动同步（默认）" },
                    { value: "manual_only", label: "仅手动同步" },
                    { value: "off", label: "关闭" },
                  ]}
                />
              )
            }
          />
        </div>
      </Card>
    </div>
  );
}
