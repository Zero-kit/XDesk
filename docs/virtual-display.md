# 虚拟显示器

在桌面客户端的「显示与隐私」中设置被控主机。Web 和 Android 控制端沿用屏幕选择与无线副屏入口。

## 自动模式

- 新装桌面客户端默认关闭自动模式，可在「显示与隐私」中开启。默认分辨率为 2560 × 1440，刷新率为 60 Hz。选用 120 Hz 时会尝试回退到 60 Hz。Windows 两种模式均不可用时保持驱动默认模式。
- 仅在成功枚举且活动输出为空时创建。已有可用虚拟输出也会阻止创建。手动「无线副屏」单独管理引用，多个控制端可共用。命令行显式传入 `-virtual-display` 会强制创建，桌面自动模式使用 `-auto-virtual-display`。
- macOS 使用 Core Graphics 重配置通知和定期复查，Windows 按活动输出轮询。输出变化后至少稳定 750 ms 才执行操作。自动创建的屏幕按 ID 排除。
- 物理屏恢复时优先选择物理主屏，并行迁移受影响的会话。每个迁移中的会话必须通过 WebRTC、QUIC 或 WebSocket 成功写出新采集任务的关键帧，再次确认拓扑后才释放自动屏。确认点在主机写出端，客户端解码显示仍可能有短暂停顿。等待超过 6 秒会保留虚拟屏，尝试将失败的会话切回，10 秒后重试。若此时再次拔线，新的显示状态会解除等待。
- Windows 激活虚拟屏时，若 CCD 查询因显示拓扑变化返回缓冲区不足，主机会重新读取路径和模式数量，最多查询三次。混合缩放的多屏环境使用 DXGI 的物理像素坐标定位远程绝对指针。参见 [Microsoft CCD 查询说明](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-querydisplayconfig)。
- 连接 Windows 主机时，可从串流顶栏点击「+」在当前连接添加无线副屏，默认请求 1920×1080。切回主屏后仍保留副屏标签，直到创建它的连接断开且无人使用。macOS 手动副屏在最后一位使用者断开或切走后回收。自动模式开启且仅剩这块屏时，会将它转为自动屏，避免短暂无屏。
- MacBook 合盖时请接通电源并确保机器保持唤醒。虚拟显示器依赖系统提供的 CGVirtualDisplay 和屏幕录制权限。

## Windows

显示器熄屏时，Windows 仍可能把它列为活动输出，自动模式不会因此新增虚拟屏。普通物理屏串流会向系统请求点亮并保持显示，可能让现场人员看到桌面。需要保持现场隐私时，请在连接前配置隐私模式。详见[显示电源请求](platform-implementation.md#2-隐私模式电源操作与进程生命周期)。

1. 在「显示与隐私」中点「安装驱动」并确认管理员授权。客户端从 [VirtualDrivers 26.12.3](https://github.com/VirtualDrivers/Virtual-Display-Driver/releases/tag/26.12.3) 下载对应架构的 Driver Only 包。
2. 安装程序先核对[官方 SHA-256](https://github.com/VirtualDrivers/Virtual-Display-Driver/releases/expanded_assets/26.12.3)，再检查 MttVDD.cat 的 Authenticode 信任状态和 SignPath Foundation 发布者。通过后调用 PnPUtil 将 INF 加入驱动库。升级版本时需同时复核两个资产和签名主体。
3. 启用系统服务，或以管理员身份启动桌面客户端。已安装的服务需要应用配置并重启，工作进程才会收到新参数。
4. 工作进程使用 [SwDeviceCreate](https://learn.microsoft.com/en-us/windows/win32/api/swdevice/nf-swdevice-swdevicecreate) 枚举 MttVDD，按 XDesk 设备实例或驱动注册表键识别输出。使用 ChangeDisplaySettingsExW 先测试、再临时应用模式。保留默认的句柄生命周期，正常停止时调用 [SwDeviceClose](https://learn.microsoft.com/en-us/windows/win32/api/swdevice/nf-swdevice-swdeviceclose)，进程退出时由系统回收句柄。服务工作进程监视父服务的进程句柄，父服务意外退出后启动清理，最多等待 8 秒。驱动包留在驱动库供复用。
5. [上游驱动](https://github.com/VirtualDrivers/Virtual-Display-Driver/blob/26.12.3/Virtual%20Display%20Driver%20%28HDR%29/MttVDD/Driver.cpp) 的 SETDISPLAYCOUNT 会改写全局设置。XDesk 保留已有 XML 和第三方设备。若现有驱动配置定义多个输出，设备枚举行为取决于该配置。
6. 「卸载驱动」是独立操作。XDesk 只记录本次新加入驱动库、且签名目录摘要与已验证安装包一致的驱动。卸载前重新核对该记录和驱动文件，并确认没有设备使用它。需要先关闭虚拟屏，且远控应已切到其他显示输出。XDesk 不强制删除正在使用的驱动，也不移除未能确认来源的旧驱动。

### 升级与卸载

- 覆盖安装保留 XDesk 系统服务、自启动和本机数据。应用内更新使用 NSIS 更新模式，MSI 原目录覆盖安装会在移除旧包前停掉本安装所属的服务，并等待关联进程退出。提交或回滚后恢复原先运行或暂停的服务。旧包移除过程跳过正式卸载清理。手动使用 NSIS 时选择保留现有安装。
- 正式卸载会停止并移除指向本安装目录的 XDesk 服务和自启动任务，并结束本安装目录下的相关进程。驱动包默认保留；需要移除时，请在卸载应用前使用「卸载驱动」。
- 两种安装器都默认保留本机数据。NSIS 可勾选删除应用数据；MSI 可在当前用户会话中执行 `msiexec /x "XDesk.msi" XDESK_DELETE_USER_DATA=1` 并换成实际安装包路径。

## Linux

客户端读取 XRandR 的活动输出名和 DRM 的 Virtual 连接器状态。名称匹配为启发式检测，Wayland 下部分输出仅合成器可见。根据 KDE、GNOME、wlroots、其他 Wayland 或 X11 显示配置指引。配置后点「重新检测」。主机沿用当前采集路径，系统输出和内核模块由用户管理。

## 真机验收

| 场景 | 验收标准 |
| --- | --- |
| Mac 连续拔插、唤醒、合盖接电 | 仅无输出时创建一块屏幕，接回后停止使用虚拟屏 |
| 两个视频会话，另有文件会话 | 视频首帧全部确认后释放，文件会话不阻塞，单路失败保留自动屏 |
| Windows x64 和 ARM64 | 核验 UAC 取消、下载或签名失败、驱动入库、服务重启、两种刷新率和模式回退 |
| Windows NSIS / MSI 覆盖升级与正式卸载 | 升级保留服务、自启动和用户数据；卸载移除本安装所属的服务和任务，用户数据按选择清理 |
| Windows 驱动卸载 | 第三方或未记录的包无法卸载，设备使用中的包保持原样，闲置并可确认归属的包可移除 |
| 强制结束 Windows 工作进程 | 自动设备随句柄释放，原有输出保留，服务重启后按需恢复 |
| Linux X11 和 Wayland | 核对已启用、已停用和不可探测输出，验证对应桌面指引 |

### macOS 本机回归

在仅连接一块主屏、允许屏幕录制的 Mac 上，从 `server` 目录运行下列测试。测试会短暂改变屏幕布局，使用本机 ScreenCaptureKit 和 VideoToolbox 检查 H.264 关键帧，视频仅在内存中处理。

```sh
XDESK_TEST_VIRTUAL_DISPLAY=1 go test -race -count=1 -timeout 120s -run '^TestMacVirtualDisplayLive$' -v ./internal/hostagent
```

- 测试进程检查 3840×2160 / 60 Hz 和 2560×1440 / 120 Hz 的实际像素模式、Core Graphics 回调和回收结果。
- 两路采集共享副屏，分别切回主屏。另一次测试预先创建真实虚拟屏并将它交给自动管理逻辑，验证两路迁移和回收。只有物理屏保持连接时才运行这项测试。合盖和拔线需另行验收。
- 观察进程分别在正常流程前后强制终止独立的测试子进程。只有子进程输出关键帧后才发送 SIGKILL。正常流程与异常退出测试各自独占采集进程，避免多个进程同时占用系统录屏服务。

### macOS 多会话与主机重启

同一用户的 XDesk 主机通过 `~/.xdesk/host.lock` 协调启动。独占锁由系统管理，进程退出后自动释放。文件可以保留，排障时请保留该文件。新进程最多等待 6 秒，取得锁后才初始化 AppKit 和采集服务。客户端复用相同配置的活动主机。配置变化时先等待旧主机退出，再启动新的主机。

同一主机中的多个会话分别使用 ScreenCaptureKit 和 VideoToolbox。关机流程会先取消仍在初始化和运行的采集任务，给所有任务共计 3 秒清理原生资源，然后释放临时屏幕。客户端给主机 4 秒退出时间，超时后强制终止并等待进程退出。

在 `server` 目录单独执行下列真机测试。测试在内存中检查三路 H.264 关键帧，覆盖断开一路、重启另一路、其余会话继续出帧，以及在采集启动途中退出。

```sh
XDESK_TEST_VIRTUAL_DISPLAY=1 go test -race -count=1 -run '^TestMacConcurrentCaptureLive$' -v ./internal/hostagent
```

两项真机测试应分别运行，避免观察进程同时持有采集会话。
