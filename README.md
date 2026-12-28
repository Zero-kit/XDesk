<div align="center">

<img src="client/src-tauri/icons/128x128.png" width="88" height="88" alt="XDesk" />

# XDesk

**开源、自建、低延迟的跨平台远程桌面与游戏串流系统**

`macOS` · `Windows` · `Linux` · `Web` · `Android` · [`AGPL-3.0`](LICENSE) · `Docker: ghcr.io/zero-kit/xdesk-server`

[项目官网](https://zero-kit.github.io/XDesk/) · [下载中心](https://zero-kit.github.io/XDesk/#download) · [快速部署](#快速部署) · [界面预览](#界面预览) · [架构概览](#架构概览) · [版本与开发记录](#版本与开发记录)

</div>

---

## 界面预览

![XDesk Web 设备墙，显示设备分组、在线状态和连接入口](docs/media/devices-v0.6.1.png)

Web 控制端 v0.6.1 实际运行画面，设备列表使用演示数据。[观看设备搜索动图](docs/media/device-search-v0.6.1.gif)

连接后可在性能监控中查看当前传输路径、RTT、视频码率和帧率。端到端延迟与接收码率的采样口径见[串流性能测试](docs/stream-performance.md)。

## 核心特性

- **中英文界面**
  各端默认跟随系统语言。Web 和桌面端可在登录页或主界面顶栏的主题按钮旁切换简体中文和英语，Android 可在登录页或账号页切换。新开的原生 Viewer 和文件管理器沿用桌面端语言。详见[国际化维护说明](docs/i18n.md)。
- **三端原生高性能 Viewer + 高帧率网页端**
  macOS（VideoToolbox + Cocoa）、Windows（Media Foundation 硬解 + D3D11 NV12 / P010 渲染 + WASAPI）、Linux（FFmpeg VA-API/NVDEC + SDL2）全部提供原生硬解串流窗口。内置网页端支持 WebRTC H.265 优先协商、WS 中继动态 H.265、独立 `Web Worker + OffscreenCanvas WebGL2` 解码渲染与 `AudioWorklet` 低抖动音频播放，打开浏览器即可远控。
- **设备墙与多端会话**
  设备卡片显示系统、显卡和可用的 CPU、内存数据。桌面主机上报本次进程已实际输出过的编码，首次串流前可能为空。手机上报本次共享使用的编码。桌面预览按可见范围加载，触屏可点按预览右上角刷新。开启隐私模式后，在线设备墙会隐藏该主机的预览，仍可连接。服务端、桌面端和 Android 端需配套升级。在「账号与安全」中可按设备名、系统和最近活跃时间识别并注销会话。
- **Android 控制与屏幕共享**
  设备页支持搜索、分组和仅在线筛选。可用触控板、虚拟按键或外接键鼠控制桌面。智能鼠标可选自动、相对或绝对模式。开启屏幕共享并完成系统授权后，同账号的其他设备可观看 Android 屏幕。Android 10 及以上可分享允许采集的应用播放声音，权限不足或采集失败时只传画面。
- **多路径智能传输与优先级队列**
  支持 QUIC、WebRTC P2P、TURN 和单端口 WS 中转。连接桌面主屏时，自动模式可先通过 WS 中转出画面，再在后台探测直连。观看 Android 共享时优先尝试直连，浏览器使用 WebRTC，原生端可先尝试 QUIC。WebRTC 异步发送 RTP 视频包，WS 中转将控制、音频和视频分开排队。遇到视频积压时，两条路径都会丢弃过时画面并请求关键帧，减少操作后的等待时间。
- **硬件编解码与自适应码率（ABR）**
  支持 Apple VideoToolbox、NVIDIA NVENC、AMD AMF、Intel QSV 和 H.264 / H.265 / AV1，实际编码取决于主机硬件、接收端解码能力和连接方式。开启 ABR 后，macOS VideoToolbox 和支持动态调节的 Windows 硬件 MFT 可根据网络状况实时调整视频码率。Windows、macOS 和 Android 控制端无法呈现 HDR10 时优先保留 H.265 并退回 SDR，其他解码不兼容时可回退到 4:2:0 / H.264。
- **游戏与办公级输入体验**
  智能鼠标可在 FPS 相对视角和桌面绝对定位之间切换。桌面端支持 `Cmd / Ctrl` 互换、文本及 PNG 剪贴板。Windows 和 Linux 主机可向对应玩家回传手柄震动。获授权的 macOS 主机可使用通用虚拟手柄，并向兼容 HID Haptics 的程序提供震动接口。主机用户也可开启键鼠映射。详见[手柄输入与震动](#手柄输入与震动)。
- **Web 麦克风转发**
  在 HTTPS 或 localhost 打开 Web 串流，进入控制模式，点击工具栏「麦克风」并授权。声音从浏览器单向传到桌面主机，主机确认虚拟输入设备可用后才开启。页面隐藏、进入仅观看、断开或切换链路都会停止转发，恢复后需重新点击授权。详见[虚拟麦克风配置](docs/feature-matrix.md#虚拟麦克风)。
- **双栏文件传输与断点续传**
  Web、Windows、macOS、Linux 的设备管理和串流菜单共用独立文件管理器。支持双向拖放、文件夹 ZIP 传输、上传断点续传、SHA-256 校验与任务重试，单个文件上限 512 MiB。
- **桌面文件剪贴板**
  Windows、macOS 和 Linux X11 可在文件管理器跨机复制与粘贴普通文件。复制时同步清单，目标系统读取文件剪贴板时传输内容。需要被控端开放文件传输权限。详见[跨端功能矩阵](docs/feature-matrix.md)。
- **性能监控、隐私与会话管理**
  Web 和桌面主界面共用 shadcn 风格组件。桌面原生窗口与浏览器可按 `Ctrl/Cmd+Shift+I` 查看性能。隐私模式反馈屏幕和静音处理结果，操作记录可在审计页查询。服务端支持 30 秒一次性 WS 票据（`/api/auth/ws-ticket`）、12 小时 TURN 临时凭据、注销会话时断连和公网 TURN 私网隔离（`XDESK_TURN_DENY_PRIVATE`）。
- **单容器部署**
  服务端为纯 Go 单二进制，内嵌 Web 控制端、SQLite 数据库及与 HTTP 共用同端口的内置 STUN/TURN 中继；即使仅映射 1 个 TCP 端口（如 frp 穿透），也能通过该端口使用 WS 中转。

---

## 设备墙与串流操作

- **快速连接**　按 `Ctrl+K`（macOS 为 `⌘K`）搜索设备名、分组、备注、系统或显卡。用方向键选择设备，按 `Enter` 连接。选中支持相应工具的桌面主机时，按 `Shift+Enter` 打开文件管理，按 `Alt+Enter` 打开终端。
- **整理设备**　在设备操作菜单中选择「重命名」或「分组与备注」。输入框内按 `Enter` 保存，按 `Esc` 取消。当前分组的最后一台设备移出或被删除后，设备墙自动回到「全部」。
- **仅观看模式**　在设备卡片「连接」旁的下拉菜单中选择「仅观看」，或在串流内按 `Ctrl+Alt+V`（macOS 为 `⌃⌥V`）随时切换与恢复控制。进入后自动释放本地按键、触控拖拽与手柄状态，屏蔽输入与剪贴板发送，并保留多屏切换。
- Windows 和 macOS 原生 Viewer 在「操作 → 设备工具」中打开独立文件管理、远程终端或多屏与启动器。Linux 原生 Viewer 的对应快捷键依次为 `Ctrl + Alt + 4 / 5 / 6`，首帧显示后标题栏会短暂提示常用快捷键。这些入口由桌面客户端提供，打开工具时保留原有串流。
- Web 串流顶部的 XDesk 胶囊可水平拖动并记住位置，闲置后贴顶收起。点胶囊或按 `Ctrl / ⌘ + Shift + H` 展开，在「?」中查看快捷键。截图、模拟键入、传文件、打开文件管理和刷新画面后会收起更多工具。画质和帧率可以连续调整。
- **帧率与省流**　可选 30 / 60 / 120 / 144 FPS，Linux 原生 Viewer 对应快捷键为 `Ctrl+Alt+0/7/8/9`。移动网络下可先试「省流」和 30 FPS。若想保留较高帧率，可在 Web 或桌面端的「串流与输入」、Android 账号页的「串流与输入默认偏好」设置「视频码率上限」。帧率可跨端同步，码率上限仅在本机生效。
- **远程操作**　隐私模式会反馈主机屏幕与静音的处理结果，提示部分生效时请检查主机。Ctrl+Alt+Del 需要 Windows 主机启用系统服务。唤醒回执表示有在线主机发出了唤醒包，目标设备上线需等待实际状态更新。远程升级按设备创建更新任务，任务排队后可跟踪安装结果。
- **断开锁屏**　开启后，最后一个桌面会话结束约 5 秒后尝试锁屏，期间重连会取消。手动锁屏等待系统确认。macOS 需要辅助功能权限，Linux 依赖桌面会话和 `loginctl` 的锁屏状态。若未能确认，请在主机上核实。
- **后台降帧**　原生串流窗口最小化、Web 标签页隐藏或 Android 串流页面暂停时，桌面被控端将该会话的视频采集目标降至 1 FPS。回到前台后恢复原帧率设置。后台仍会产生流量，结束使用时可断开连接。
- Web 串流页和独立文件页可批量上传文件。传输面板显示进度、平均速度和预计剩余时间，支持折叠、限速、取消、重试与清理记录。文件按队列传输，上传完成以主机确认写入为准。串流拥堵时自动降低文件传输速度。单个文件上限 512 MiB。
- Web 与桌面客户端的审计页可按设备筛选、展开长详情、每次加载 100 条记录。筛选和导出作用于已加载的记录。

各端入口、支持条件和新增功能检查步骤见[跨端功能矩阵](docs/feature-matrix.md)。提交用户功能变更时，请同步核对桌面默认原生 Viewer、WebView、浏览器及 Android 的覆盖情况。

## 自动虚拟屏

macOS 和 Windows 桌面客户端默认开启自动虚拟屏，可在「显示与隐私」中调整。主机成功检测到当前没有活动显示输出时，才会尝试创建虚拟屏。已有可用虚拟屏时沿用现有输出。默认分辨率为 `2560 × 1440`，刷新率为 `60 Hz`，可选 `120 Hz`，实际模式取决于系统和驱动。

| 被控主机 | 使用条件 |
| --- | --- |
| macOS | 授予屏幕录制权限。MacBook 合盖使用时请接通电源并保持唤醒。 |
| Windows | 在「显示与隐私」中安装 VirtualDrivers VDD，启用系统服务或以管理员身份运行客户端。已安装服务时，修改配置后需应用并重启服务。 |
| Linux | 在桌面环境中配置虚拟输出，再点「重新检测」。Wayland 下按系统提示选择共享屏幕。 |

macOS 和 Windows 在物理屏恢复后会迁移受影响的串流会话。主机确认各路新画面的关键帧已写出后，再释放自动创建的虚拟屏。需要在现有主屏旁增加一块屏幕时，使用「无线副屏」。详见[虚拟显示器指南](docs/virtual-display.md)。

## 多屏、无线副屏与应用启动器

请同步更新控制端、被控端和服务端。桌面端和 Web 的在线设备卡片提供「多屏同显 · 无线副屏 · 应用与游戏」入口。打开列表只建立控制连接，选屏后才会接收视频。

- **多屏同显**。Windows 和 macOS 被控端可分别采集多块屏幕。桌面端通过独立 WebView 窗口按本地显示器顺序排列，可以拖动窗口重新分配。Web 在同一页并排显示，也可以点单块屏幕开新窗口。每块屏幕独立串流，副窗口默认静音并停用剪贴板同步。外网带宽有限时建议只打开正在使用的屏幕。
- **无线副屏**。在设备卡片打开 Web 入口。也可在 Web 或 Android 的串流工具栏中操作，控制 Windows 时点「＋」，控制 Mac 时点「无线副屏」。主机需有主屏，macOS 需支持虚拟显示并允许屏幕录制，Windows 可使用已有扩展屏，或按[虚拟显示器指南](docs/virtual-display.md)安装 VirtualDrivers VDD 并启用系统服务。Windows 分辨率取决于驱动。多个连接共用一块虚拟副屏，最后一个使用它的会话结束时会尝试移除本次临时创建的屏幕。已有屏幕保留。
- **应用与游戏**。先在被控桌面端「被控安全与无人值守 → 应用与游戏启动器」中添加应用绝对路径或 Steam App ID，最多 32 项。可直接选择本机应用、编辑、排序、测试启动，或扫描 Steam 库后勾选游戏。Windows 支持解析指向本地 EXE 的无参数快捷方式。Android 可从设备卡片直接启动。控制端只发送已列出的项目 ID，不能附加命令行参数。启动结果表示主机是否接受启动请求，进入桌面可确认应用状态。
- **命令行 Host**。也可设置环境变量 `XDESK_LAUNCHERS`，例如 `[{"name":"计算器","kind":"app","target":"/System/Applications/Calculator.app"},{"name":"Dota 2","kind":"steam","target":"570"}]`。Windows 使用本地 `.exe` 路径，Linux 使用绝对路径，macOS 支持 `.app`。游戏需已安装 Steam 并登录。仅添加可信目标，启动进程需要普通用户身份。

## Android 虚拟按键与指针

Android 客户端支持 Android 8.0（API 26）及以上版本，APK 包含 `arm64-v8a` 和 `x86_64`。屏幕共享为仅观看模式，Android 10 及以上可按系统和应用授权共享播放音频。共享前可选长边和帧率，分别为 960 像素 24 FPS、1280 像素 30 FPS 和 1920 像素 60 FPS。高档无法启动时尝试中档。同一手机的观看者共用视频规格，可独立静音。观看端进入后台时，手机暂停向该连接发送媒体，恢复时请求关键帧。

外接键鼠支持指针捕获、常用组合键与功能键。文本剪贴板同步仅在控制页位于前台、获得焦点且允许操作时启用，跳过标记为敏感的内容与 URI。

串流工具栏中选择「虚拟按键 → 显示按键」。按住 WASD 圆盘滑动可斜向移动，同时可按其他键。进入「编辑布局」后拖动位置，点按修改大小、键值或删除，最后点「保存」。支持 `CTRL+SHIFT+S` 等组合键及 `LMB`、`MMB`、`RMB` 鼠标键。游戏、办公和自定义方案按设备及横竖屏分别保存。

在「智能鼠标」选择自动、相对或绝对模式，账号默认与单设备覆盖均可跨端同步。「光标显示」可选本地、远程或隐藏。远程光标随画面传输，串流切换为 SDR。

「指针大小」可选 60%、75%（默认）和 100%。该设置调整触控板或虚拟鼠标的本地指针，放大画面不会放大指针。

## 手柄输入与震动

将手柄连接到控制端，再进入串流并按一次按键。每台桌面主机最多同时分配 4 个手柄槽位。多人连接时，震动只返回给操作该手柄的会话。控制端需要支持震动的系统接口和硬件，Android 优先使用手柄振动器，没有时可使用手机振动器。

- **Windows 主机**需要安装 ViGEmBus，支持手柄输入与震动。
- **Linux 主机**需要运行 XDesk 的用户能写入 `/dev/uinput`。震动还需要读权限和内核支持 `FF_RUMBLE`。只有写权限时仍可使用手柄输入。通过 Wayland 桌面门户连接时，还要在系统提示中允许键盘和鼠标控制。
- **macOS 主机**在「本机被控」里显示当前安装包是否具有虚拟手柄授权。获得授权的主机使用 `IOHIDUserDevice` 创建通用手柄。仅当游戏或应用识别该设备并写入 HID Haptics 报告时，主机才能回传双马达震动。使用 Apple Game Controller 的游戏可能忽略虚拟 HID 设备。临时签名或本地重签无法授予此能力。

如果 Mac 或游戏不接受虚拟手柄，在主机端授予 XDesk「辅助功能」权限，打开「本机被控 → 手柄映射为键鼠」并重新连接。此选项默认关闭，创建虚拟手柄失败时不会自行开启。

- 左摇杆对应 WASD，右摇杆控制鼠标，十字键对应方向键。
- LT 和 RT 分别对应鼠标右键和左键，LB 和 RB 分别对应 Q 和 F。
- A、B、X、Y 依次对应空格、Ctrl、R、E。按下左右摇杆分别对应 Shift 和 C，Start 和 Back 分别对应 Esc 和 Tab。

## 本地 TCP 端口转发

在被控端「本机被控」开启「允许端口转发」，选择允许的目标地址和端口。在桌面控制端的设备卡片打开「设备工具 → 端口转发」，新建并启用规则。规则默认监听 `127.0.0.1`，在控制端通过 `127.0.0.1:<本地端口>` 连接。

需要其他设备访问时，在该规则开启「监听所有 IPv4 接口（0.0.0.0）」，然后从其他设备连接控制端的实际 IPv4 地址和本地端口，例如 `192.168.1.20:18080`。运行中或正在启用的规则须先停用，才能更改监听范围。能连到该端口的设备无需登录 XDesk 即可访问目标服务，请在可信网络中使用。

关闭管理窗后转发继续，设备卡片会显示监听数。停用规则、撤销权限或退出客户端会释放端口。详见[本地端口转发](docs/port-forward.md)。

## 独立文件管理与远程终端

在 Web 或桌面端在线设备卡片中选择「文件」或「终端」。串流菜单的「文件管理」也会打开同一台设备的文件窗口。关闭串流后，独立窗口中的传输继续进行。直接拖到串流画面的快传随串流结束。文件管理和终端分别在独立窗口打开，顶部的快捷按钮可以打开另一项工具。两种工具都无需采集屏幕。

- 终端窗口内点击「＋」新建标签，点击窗口图标另开终端窗口。双击标签可重命名，拖动可排序。每个标签都有自己的连接和 Shell，切到后台仍可运行，关闭标签或断线会结束对应会话，重连会启动新的 Shell。
- 终端中按 `⌘T`、`⌘W`、`⌘N`（macOS）或 `Ctrl+Shift+T`、`Ctrl+Shift+W`、`Ctrl+Shift+N`（Windows / Linux）分别新建标签、关闭当前标签、新建窗口。`Ctrl+T/W/N` 留给远端 Shell。浏览器可能保留这些快捷键，Web 端可用标签栏按钮。

- 独立文件页分为本机和远端两栏。桌面端默认打开本机主目录，可用快捷按钮跳转到桌面、下载、文档，或点击「浏览…」选择目录。点击路径栏可粘贴绝对路径，按 Enter 跳转、Esc 取消。点击「上级」可返回文件系统根目录或 Windows 盘符列表。在两栏打开目标目录，再拖放文件、双击文件名或点击「上传」「下载」。文件夹可打包为 ZIP 上传或下载。桌面端支持在有权限的目录中新建文件夹、重命名、删除和定位文件。传输任务使用发起时的目录，桌面端下载遇到同名文件会自动编号。
- Web 端支持目录授权的浏览器可选本机文件夹，浏览范围止于所选目录，其他浏览器通过文件选择器上传、浏览器下载目录接收。Linux 桌面端的文件夹选择器需要 Zenity 或 KDialog。
- 桌面客户端默认开启「允许远程终端」和「允许文件管理与传输」。同账号设备可在本机执行命令。可在「被控安全与无人值守」中分别关闭，已保存的关闭设置会保留。独立命令行 Host 需用 `-allow-terminal` 开启终端，用 `-disable-files` 禁用文件操作。
- Windows 系统服务模式下，调整终端、文件或启动器设置后，用管理员权限点击「应用并重启服务」。重启会中断远程连接。服务启动失败时会尝试恢复原配置。终端只使用已登录用户的非提权令牌，无法取得时拒绝启动。macOS 和 Linux 禁止用 root 启动远程终端。
- Windows 覆盖升级后，已有系统服务会读取原服务端和账号对应的本机设备 ID。如果首次登录时才生成该 ID，服务会自动用它重连，保留已有服务设置。
- 终端能够执行用户权限范围内的命令，包括访问文件。文件管理开关只管控 XDesk 文件协议。仅在受信设备上启用终端，公网部署请使用 HTTPS/WSS 和可信的中转服务器。
- Web、桌面与 Android 的审计页均支持按设备与时间筛选、展开详情、继续加载和导出当前结果。可搜索设备 ID、来源、IP、事件名及原始详情。日志记录工具连接、切换、终端打开、退出和拒绝事件，不保存终端输入和输出。请同步更新服务端与被控端，确保权限检查、审计和有序传输生效。

## 平台与硬件支持

| 平台 | 控制端（Viewer） | 被控端（Host） | 视频硬编 / 硬解 | 音频 | 剪贴板 |
| --- | --- | --- | --- | --- | --- |
| **macOS** | 原生 Cocoa + VideoToolbox | ScreenCaptureKit + VideoToolbox | H.264 / H.265，支持 AV1 硬解的机型可接收 AV1 | CoreAudio AudioQueue (Opus) | 文本 + 图片 |
| **Windows** | 原生 Win32 + D3D11 + MediaFoundation | DXGI + Hardware MFT / FFmpeg 硬编 | H.264 / H.265 / AV1（硬件及系统组件支持时） | WASAPI 回环与播放 (Opus) | 文本 + 图片 |
| **Linux** | 原生 SDL2 + FFmpeg | X11 + FFmpeg 或 Wayland + PipeWire / GStreamer | VA-API / NVDEC 硬解（自动回退软解） | PulseAudio / SDL2 (Opus) | 文本 + 图片 |
| **Web 浏览器** | WebRTC + WebCodecs（Worker + WebGL2） | — | H.264 / H.265 / AV1（依赖浏览器） | WebRTC / AudioWorklet Opus | 文本 + 图片 |
| **Android** | 触控、外接键鼠、虚拟按键、手柄 | 屏幕共享（仅观看） | MediaCodec，按设备能力选择 H.264 / H.265 / AV1 | 串流播放、可选共享音频 | 文本 |

### 编码和显示选择

- 「自动」支持 120 / 144 FPS 下使用 AV1。控制 Windows 或 Linux X11 桌面时，均衡和省流画质会在本机具备解码能力时尝试 AV1，主机需要 FFmpeg 和可用的 AV1 硬件编码器。原画画质设置视频限速时也可尝试。不限速时，WS 和 QUIC 可以根据持续的网络压力切换编码。WebRTC 以双方协商的编码为准。
- AV1 用于 SDR。HDR10 优先使用 H.265 Main10，文字模式优先使用 H.264 4:4:4。自动 AV1 持续出现编解码积压时，优先保留请求的帧率上限并回退到 H.265 或 H.264。降低帧率后可重新评估。实际编码和回退原因见串流统计。
- Windows 的「本机被控 → 视频编码器」控制硬件编码器优先级。使用系统服务时，下次启动采集会读取已保存的选择，无需重新安装服务。选择「仅原生硬件」会停用 FFmpeg 硬编及依赖它的 AV1 发送。
- 文字模式请求 H.264 4:4:4，Web 等待主机回报实际采样后才点亮按钮。主机无法输出 4:4:4 或浏览器无法解码时回退至 4:2:0。Windows 主机请求远程光标或 4:4:4 时优先尝试 FFmpeg。仅使用原生采集或 FFmpeg 不可用时会尝试原生 4:2:0 保持画面，此时无法保证硬件光标已合成到视频。主机报告无法合成时，控制端恢复本地指针。
- 手机共享在开始时确定一种编码。若观看者无法解码，请在手机上选 H.264 后重新共享。
- HDR10 为默认关闭的实验功能。Windows 被控端需开启 HDR，支持浮点采集、P010 转换和 HEVC Main10 硬编。原生控制端可使用开启 HDR 的 Windows、支持扩展动态范围显示的 Mac 或支持 HDR10 显示的 Android 设备，均需支持 HEVC Main10 硬解。
- 在桌面控制端的「串流与输入」中，选择「自动」或 H.265、4:2:0 和「自动」或 WS 中转，打开「允许 HDR10（实验性）」。连接后使用本地光标。只有 QUIC 和 WS 可传 HDR10。WebRTC、浏览器、仅观看、主机内嵌光标、AV1 和不符合要求的设备使用 SDR。
- Windows 控制端需在 10 位屏幕上开启系统 HDR，并支持硬解输出 P010。按 `Ctrl+Shift+I` 查看实际动态范围。窗口移到 SDR 屏幕后会回退到 SDR。回到 HDR 屏幕后，关闭串流窗口并重新连接可再次检测。跨机型色彩和延迟需在实际硬件上验证。

Linux 被控端按桌面环境准备采集依赖。

- **X11**　安装支持 `x11grab`、`mpdecimate`、H.264 编码和 AVI 封装的 FFmpeg。可用 NVENC、VA-API 或 `libx264`。AV1 需要支持该编码的 NVENC 或 VA-API 和 IVF 封装。AVI 仅用于 H.264 本机管道标记帧边界，静态画面的最后一帧无需等待下一帧即可发送。
- **Wayland**　当前提供单画面采集。优先使用支持 ScreenCast 和 RemoteDesktop 的 `xdg-desktop-portal` 后端、PipeWire、Python 3 的 PyGObject（Gio / GLib）及 GStreamer。安装 GStreamer 的 `Gst-1.0` 类型信息后，支持动态调码的 `x264enc` 可在同一次屏幕授权内直接改码率、请求关键帧。控制端切到后台时，采集管道在转色和编码前限帧，回到前台时请求新关键帧。缺少该组件时自动改用命令行管道。请确认 `gst-launch-1.0` 和 `pipewiresrc`、`videorate`、`valve`、`videoconvert`、`x264enc`、`multipartmux`、`fdsink` 等插件可用。wlroots 桌面还可使用支持 `libx264` 和 AVI 封装的 `wf-recorder`。
- **Wayland 输入授权**　在桌面门户中选择屏幕并允许键盘和鼠标控制。仅允许分享画面时无法使用完整的远程输入。自动锁鼠需要指针控制权限及桌面通过 PipeWire 提供的 `SPA_META_Cursor`。本地光标模式支持自动锁鼠。Web 和桌面 WebView 在控制模式下还可单独绘制远程光标，同时保留自动锁鼠，切换时复用已有元数据流。直接将指针嵌入视频时没有独立元数据。桌面未提供光标状态时可手动选择相对或绝对模式。

---

## 快速部署

### 方式一：Docker Compose（推荐）

在仓库根目录启动服务。默认从源码构建，数据库保存在宿主机的 `./data` 目录。Linux 首次部署前请确保该目录对容器用户 UID 10001 可写。

```bash
# 仅首次在 Linux 新建目录时执行
[ -d ./data ] || sudo install -d -m 0750 -o 10001 -g 10001 ./data
docker compose up -d --build
```

启动后可直接打开 `https://localhost:8080`。服务端默认离线生成自签名证书，首次连接请对照服务端日志核对 SHA-256 指纹。也可在本机使用 `http://localhost:8080`。按向导创建首个管理员账号，其他设备填写可访问的服务器地址。首次启动时，服务端会生成 JWT 签名密钥并保存在 SQLite 中。若使用外部密钥，请通过 `XDESK_JWT_SECRET` 持续传入同一值。

在桌面或 Android 登录页点击服务端地址旁的编辑按钮，输入域名或 IP 和端口，例如 `desk.example.com:8080`，点击「测试并保存」。省略协议时使用 HTTPS。连接成功后显示响应时间，检测失败时保留当前服务器和地址草稿。Android 访问局域网时可在此授权。

使用预构建镜像时，在 [docker-compose.yml](docker-compose.yml) 中启用 `image: ghcr.io/zero-kit/xdesk-server:latest` 并移除 `build` 段，执行 `docker compose pull && docker compose up -d`。镜像支持 `linux/amd64` 和 `linux/arm64`。

测试环境可用 `ghcr.io/zero-kit/xdesk-server:dev` 跟踪最新预览版，或使用 `:0.6.2-dev.1` 这样的固定标签部署指定预览版。

#### 升级与数据备份

信令和媒体封装仅使用当前格式。升级时请一并替换服务端、桌面主控与被控组件、Android 客户端，并刷新已打开的浏览器页面。请勿混用不同批次的构建，回滚时也应成套操作。数据库使用 SQLite 结构版本 5。服务只接受空库或当前结构，其他版本会停止启动并保留原数据。可用 `sqlite3 -readonly data/xdesk.db 'PRAGMA user_version;'` 核对。桌面主机配置缺字段或包含未知字段时会关闭远控、文件、终端、端口转发和自启，需在客户端重新确认设置。

升级前建议先对 SQLite 数据库做一致性备份（避免直接拷贝运行中的 WAL 文件）：

```bash
sqlite3 data/xdesk.db ".backup data/xdesk.db.bak"
# 或先停止容器再备份整个 ./data 目录：
docker compose stop && cp -a data data.bak && docker compose up -d
```

SQLite 的 `.backup` 不包含自动生成的 TLS 文件。如需保留原有证书身份，请一并安全备份 `data/xdesk.db.tls/`，恢复时保持私钥仅服务端用户可读。

生产环境推荐使用固定版本标签（例如 `ghcr.io/zero-kit/xdesk-server:0.5.6`），变更标签后执行 `docker compose pull && docker compose up -d` 即可完成升级。

**默认端口**

| 端口 | 协议 | 用途 |
| --- | --- | --- |
| `8080` | TCP | Web 控制端、REST API、WebSocket 信令与单端口中转（`/ws/relay`） |
| `8080` | UDP | 内置 STUN / TURN 入口（与 HTTP 共用同端口） |
| `49152-49252` | UDP | TURN 中继媒体转发端口段 |

<details>
<summary><b>自定义端口（如 18080）、HTTPS 反向代理、frp 单端口穿透与宿主机网络</b></summary>

#### 自定义宿主机端口（例如改用 `18080`）

在 [docker-compose.yml](docker-compose.yml) 的 `environment` 下设置 `XDESK_PUBLIC_HOST` 为公网域名或 IP。使用以下命令将 HTTP 和 STUN/TURN 的宿主机端口同时映射到 `18080`。

```bash
XDESK_PORT=18080 docker compose up -d
```

后续重建容器时继续传入 `XDESK_PORT`，也可将其写入同目录的 `.env` 文件。

#### 同一端口使用 HTTP 和 HTTPS

直接运行 `./xdesk-server` 就能在 `XDESK_ADDR` 上使用 HTTP、HTTPS、WS 和 WSS。默认不需要网络、域名或预先配置的证书。设置 `XDESK_HTTPS_ONLY=true` 可关闭明文入口，包括使用自签名证书时。

**自动证书**

- 每个部署独立生成自签名服务器证书和私钥，存储目录为 `XDESK_DB_PATH` 后加 `.tls/`，默认为 `./data/xdesk.db.tls/`，容器内为 `/app/data/xdesk.db.tls/`。可向客户端提供 `cert.pem`，请勿传出 `key.pem`。使用内存数据库时证书仅在进程内有效。
- 证书覆盖 `localhost`、IPv4 和 IPv6 回环地址及明确指定的监听主机。未设置对外地址时，签发时加入本机主机名，监听所有接口时还会包含本机私网 IP。这些名字和地址对连接者可见。容器、端口映射或局域网地址发生变化时，可在启动前设置 `XDESK_PUBLIC_HOST` 为实际访问的域名或 IP。例如 `XDESK_PUBLIC_HOST=192.168.1.20 ./xdesk-server`。指定后不再自动发现主机名和网卡地址。
- 重启复用已有证书。显式配置的地址范围变化或证书有效期剩余 30 天时，用原私钥重新签发一年有效的证书。默认监听所有接口且未指定对外地址时，自动发现的地址保留至续签，以便容器重建后保持指纹稳定。自签名证书需要客户端信任。请通过可信途径核对服务端启动日志中的 SHA-256 指纹，重新签发后也要重新核对。默认 Android 包需要系统信任的证书链。
- 服务器本机可运行 `./xdesk-server -healthcheck`，或执行 `curl --cacert ./data/xdesk.db.tls/cert.pem https://localhost:8080/api/health` 检查 HTTPS。

**使用已有证书**

同时指定 PEM 证书链和私钥时优先使用这对文件，不改动自动证书。示例中的证书需覆盖实际访问的域名。

```bash
XDESK_ADDR=:8080 \
XDESK_TLS_CERT=/etc/xdesk/tls/fullchain.pem \
XDESK_TLS_KEY=/etc/xdesk/tls/privkey.pem \
./xdesk-server
```

配置后可用 `https://desk.example.com:8080` 访问，HTTPS 客户端会使用 WSS。双协议模式也接受 `http://desk.example.com:8080`，不会强制跳转。HTTP 会明文传输登录凭据和会话数据，公网建议同时设置 `XDESK_HTTPS_ONLY=true`，关闭明文入口。请在客户端直接填写最终的 HTTPS 地址。

在 Docker Compose 中改用外部证书时，将证书和私钥放在仓库根目录的 `tls/` 下，取消 [docker-compose.yml](docker-compose.yml) 中两个证书变量和只读挂载的注释，确保容器用户 UID 10001 能读取证书和私钥。无需额外映射 TCP 端口。可通过 `docker compose exec xdesk-server /app/xdesk-server -healthcheck` 在容器内检查 HTTPS。

外部证书须在有效期内，适用于服务器身份验证，且包含访问域名或 IP 对应的主体备用名称（SAN）。证书配置不完整、文件无法读取、证书无效或密钥不匹配时会停止启动。运行中每分钟检查一次，校验成功后新连接使用更新后的证书。替换失败时继续使用上一对并记录错误。健康检查会核对挂载的证书和服务状态，换证尚未加载时可能短暂失败。外部证书的签发和续期由部署方负责。独立的 TURN over TLS 监听器仍需使用另一 TCP 地址或端口。

#### 套用 Nginx / Caddy HTTPS（`443`）反向代理

HTTPS 反向代理负责 Web 和信令连接。内置 STUN/TURN 还需单独开放 UDP 端口。

1. 将域名反代到 `http://127.0.0.1:8080`（需开启 WebSocket `Upgrade` / `Connection` 与 `X-Forwarded-Host` 透传）。
2. 防火墙放行 `UDP 8080`（或宿主机映射的外部 UDP 端口）及 `UDP 49152-49252`。
3. 管理员登录 Web 或桌面端，进入「账号与安全 → 服务端全局配置 → STUN / TURN 内置中继 → 高级配置」，将「对外 STUN / TURN 端口」设为宿主机开放的 UDP 端口。也可在服务启动前设置 `XDESK_TURN_PUBLIC_PORT`。

#### 通过 frp 单 TCP 端口穿透部署（无需映射任何 UDP 端口）

`frpc.toml` 只需映射 1 个 TCP 端口：

```toml
[[proxies]]
name = "xdesk"
type = "tcp"
localIP = "127.0.0.1"
localPort = 8080
remotePort = 8080
```

客户端仅使用服务端下发的 STUN / TURN 地址，默认使用自建服务。没有可用的 ICE 配置时，仍可尝试局域网连接和 WS 中继。仅转发 TCP 时，内置 STUN/TURN 的 UDP 入口无法通过这条隧道访问。直连失败时，客户端可通过同端口的 `/ws/relay` 中转。

#### Linux VPS 宿主机网络模式

如希望容器直接使用宿主机网络，可在 [docker-compose.yml](docker-compose.yml) 中注释整个 `ports` 配置段并启用 `network_mode: host`。

</details>

<details>
<summary><b>方式二：单二进制部署与常用环境变量</b></summary>

在目标主机的仓库根目录执行。以下命令适用于 Linux 和 macOS，需安装 Node.js 22 的最新补丁版或更高版本、npm 和 Go 1.24 或更高版本。先构建 Web，再编译服务端，生成的二进制会包含 Web 页面。

```bash
(cd web && npm ci && npm run build)
mkdir -p bin
(cd server && CGO_ENABLED=0 go build -ldflags="-s -w" -o ../bin/xdesk-server ./cmd/xdesk-server)
./bin/xdesk-server
```

使用 Docker Compose 时，将下表中的服务端变量写入服务的 `environment` 段。

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `XDESK_ADDR` | `:8080` | HTTP、HTTPS、WS、WSS 共用的 TCP 监听地址 |
| `XDESK_TLS_CERT` / `XDESK_TLS_KEY` | 留空 | 留空时离线生成自签名证书。两项同时指定时使用外部 PEM 证书链和私钥 |
| `XDESK_HTTPS_ONLY` | `false` | 设为 `true` 时只允许 HTTPS 和 WSS，适用于自动和外部证书 |
| `XDESK_DB_PATH` | `./data/xdesk.db` | SQLite 数据库路径 |
| `XDESK_JWT_SECRET` | 自动生成并持久化 | JWT 签名密钥（建议生产环境显式指定） |
| `XDESK_PUBLIC_HOST` | 留空 | 外部域名（含 DDNS）或 IP，加入自动证书。启动时及每 5 分钟自动解析刷新 TURN Relay IP |
| `XDESK_TURN_PORT` | 跟随 `XDESK_ADDR` | 内置 STUN / TURN 容器内监听 UDP 端口 |
| `XDESK_TURN_PUBLIC_PORT` | 留空 | 对外下发的 STUN / TURN 端口覆盖（反代 / 端口映射场景使用） |
| `XDESK_TURN_MIN_PORT` / `XDESK_TURN_MAX_PORT` | `49152` / `49252` | TURN 中继 UDP 转发端口段 |
| `XDESK_DISABLE_TURN` | `false` | 设为 `true` 可停用内置 STUN/TURN，仅下发显式配置的地址 |
| `XDESK_STUN_URL` / `XDESK_TURN_URL` | 留空 | 自定义 STUN 和 TURN 地址 |
| `XDESK_TURN_TLS_CERT` / `XDESK_TURN_TLS_KEY` | 留空 | 同时设置证书链和私钥文件路径可开启内置 TURN over TLS |
| `XDESK_TURN_TLS_HOST` | 跟随公网主机名 | 证书覆盖且客户端可访问的 TURN TLS 主机名 |
| `XDESK_TURN_TLS_ADDR` | `:443` | 独立 TURN TLS 监听地址。与 HTTPS 使用不同监听地址，或经 TCP 入口按域名分流。Docker 也需映射此 TCP 端口 |
| `XDESK_TURN_USER` / `XDESK_TURN_PASS` | 留空 | 外部 TURN 服务的用户名和密码 |
| `XDESK_TURN_DENY_PRIVATE` | `false` | 设为 `true` 时禁止 TURN 中继转发至私网/回环地址（公网 VPS 部署推荐开启防 SSRF） |
| `XDESK_TRUSTED_PROXIES` | `loopback` | 允许采信 `X-Forwarded-For/Host` 的反代来源（支持 `loopback` / `private` / `none` / `all` 或逗号分隔 IP/CIDR） |

</details>

---

## 架构概览

```mermaid
flowchart LR
    C["控制端 (macOS / Windows / Linux 原生 Viewer · Web · Android)"]
    S["xdesk-server (信令 · SQLite · 内置 STUN/TURN · /ws/relay)"]
    H["被控端 (桌面 Host · Android 屏幕共享)"]

    C <-->|"WebSocket 信令 / API"| S
    H <-->|"WebSocket 信令 / 心跳"| S
    C <==>|"1. 局域网 / QUIC 直连（支持时）"| H
    C <==>|"2. WebRTC P2P / TURN 中继"| H
    C <-->|"3. 同端口 /ws/relay 优先级队列中转"| S
    S <-->|"3. 同端口 /ws/relay"| H
```

桌面客户端和 Android 的手动构建工作流可通过 `server_url` 设置默认服务地址。本地构建可设置 `XDESK_SERVER_URL`，未指定时读取 `config/release.json` 的 `defaultServerUrl`。默认的 localhost 只适用于同机测试，分发前请替换为设备可访问的服务地址。桌面端登录页点击地址旁的铅笔图标可修改地址，按 `Enter` 测试连接，成功后自动保存。按 `Esc` 取消。浏览器默认连接当前站点。

Android 和桌面客户端都支持公网及局域网 HTTP。填写完整的 `http://` 地址后点击「测试并保存」。省略协议时使用 HTTPS。HTTP 会明文传输凭据和会话数据。Android 和桌面客户端连接使用自签名证书的 HTTPS 服务时，可在地址编辑区按需开启「忽略 HTTPS 证书校验」（仅对当前保存的服务端生效，默认关闭）；独立运行的 `xdesk-host` / `xdesk-viewer` 可通过 `-insecure-tls` 或 `XDESK_INSECURE_TLS=1` 开启。

Android 17 及以上访问局域网服务或使用同网段直连时需授予本地网络权限。在登录页或账号页按提示授权。拒绝该权限仍可登录公网服务，局域网连接会受限。

| 阅读主题 | 入口 |
| --- | --- |
| 组件职责、协议与仓库结构 | [架构与设计文档](DESIGN.md) |
| 控制端建连、传输选择与回退 | [P2P 与传输层演进](docs/p2p-transport-architecture.md)、[串流恢复](docs/stream-recovery.md) |
| Web 与原生控制端 | [Web 串流页面](web/src/pages/StreamPage.tsx)、[原生会话](server/internal/viewer/session.go) |
| 被控端与服务端 | [主机传输](server/internal/hostagent/agent_transport.go)、[信令网关](server/internal/signaling/hub.go) |
| 各端功能与显示支持 | [跨端功能矩阵](docs/feature-matrix.md)、[虚拟显示器指南](docs/virtual-display.md) |

## 版本与开发记录

- [下载中心](https://zero-kit.github.io/XDesk/#download) 可按稳定版、预览版和平台选择安装包，查看文件大小和 SHA-256 校验值。
- [GitHub Releases](https://github.com/Zero-kit/XDesk/releases) 提供历史版本、更新说明与版本差异链接。
- [`main` 正式版历史](https://github.com/Zero-kit/XDesk/commits/main/) 按正式发布组织。审阅两个正式版本之间的代码差异时，可选择对应标签比较，例如 [`v0.6.0...v0.6.1`](https://github.com/Zero-kit/XDesk/compare/v0.6.0...v0.6.1)。
- [`dev` 开发提交](https://github.com/Zero-kit/XDesk/commits/dev/) 保留按主题拆分的开发记录。审阅开发预览版时，可从对应标签进入提交历史。提交与发版约定见[工程规范](docs/engineering-standards.md#5-提交规范与发布前统一门禁命令)。

---

## 本地构建

### 版本和共用设置

| 要调整的内容 | 维护入口 |
| --- | --- |
| 发布版本、Android 构建号、GitHub 更新仓库、桌面及 Android 默认服务地址 | [config/release.json](config/release.json) |
| 文件传输上限、直连与中继码率（kbps）、本机视频码率上限选项、采集初始码率、桌面主机和虚拟屏默认值 | [config/stream.json](config/stream.json) |

应用图标以 `client/src-tauri/icons/icon.png` 为源图。换图后安装 Pillow，执行 `bash scripts/sync-icons.sh`，将各端生成的图标与 `config/icons.sha256` 一起提交。日常构建只校验已提交的资源。

调整默认值后，在仓库根目录运行 `python3 scripts/sync-config.py`，将生成的源码、包清单及锁文件一起提交。已保存的用户设置优先。命令行 Host 的授权选项和移动端触控偏好由各端独立管理。

发布新版本时运行 `bash scripts/bump-version.sh 1.2.3`，将示例版本替换为目标版本，也支持 `1.2.3-rc.1`。版本变化时，脚本会同步各端版本、将 Android 构建号加一，并清除上一版本的 `important` 和 `importantReason`。需要提示重要更新时，在升版后设置这两项。重复执行相同版本会保留构建号和更新提示。同版本重新发布 APK 时，可单独提高 `androidVersionCode`。发布标签使用 `v` 前缀，例如 `v1.2.3`。

### 桌面安装包

在 `web` 目录运行 `npm ci` 后，从 `client` 目录运行 `npx @tauri-apps/cli@2 build`。Tauri 调用 [build-desktop.mjs](scripts/build-desktop.mjs) 构建 Web、Host 和 Viewer。打包前重新创建专用目录 `client/src-tauri/target/xdesk-sidecars`，只收录本次目标平台的组件。Windows 本地打包可设置 `XDESK_BUNDLE_FFMPEG` 指向具有 gfxcapture 的 FFmpeg 可执行文件。CI 会校验 FFmpeg，桌面构建直接复用同一提交的 Web 产物。

### macOS 客户端构建

准备好 Xcode 命令行工具、Go、Node.js、npm、Rust、Cargo 和 Python 3。图标同步脚本需要当前 Python 环境安装 Pillow。首次构建或前端依赖变化后，先安装 Web 依赖。

```bash
(cd web && npm ci)
bash scripts/build-macos-app.sh
```

脚本会校验共享配置，构建内嵌 Web、原生 Host、Viewer 和 Tauri 客户端，生成 `bin/XDesk.app`。可用 `XDESK_SERVER_URL` 指定默认服务器，用 `CODESIGN_IDENTITY` 指定签名身份。脚本会自动查找本地签名证书，找不到时使用临时签名。

**可选的 Mac 虚拟手柄发行构建**

执行 `bin/XDesk.app/Contents/Resources/xdesk-host -gamepad-capability` 可只读查询该进程的授权，输出 `granted` 或 `unavailable`，不会创建手柄。Apple 要求实际创建虚拟 HID 的进程持有 [虚拟 HID 权限](https://developer.apple.com/documentation/bundleresources/entitlements/com.apple.developer.hid.virtual.device)。需为主机辅助程序申请[相应能力](https://developer.apple.com/help/account/capabilities/capability-requests/)，使用包含该权限的 Developer ID 描述文件，按 [Apple 受限权限签名指南](https://developer.apple.com/documentation/xcode/signing-a-daemon-with-a-restricted-entitlement) 独立签名后再签外层应用。

```bash
python3 scripts/package-macos-hid.py \
  --app bin/XDesk.app --profile /path/XDeskHost.provisionprofile \
  --identity 'Developer ID Application: Example (ABCDE12345)' \
  --host-id io.example.xdesk.host --output-dir bin/hid-release
```

将示例替换成获批准的团队签名和辅助程序标识，输出目录须为新目录。授权版的主机位于 `Contents/Helpers/XDeskHost.app/Contents/MacOS/xdesk-host`，正式分发还需完成公证。更新时也需使用带已授权辅助程序的发行包。安装普通版后，虚拟手柄授权不会自动保留。授权只允许创建虚拟设备，[游戏是否识别](https://developer.apple.com/forums/thread/812774)取决于系统和应用。实现遵循 [USB HID Usage Tables](https://www.usb.org/sites/default/files/hut1_5.pdf) 的 Haptics 用法，输出报告依次为强马达触发、强度、弱马达触发、强度。触发值 1 保持，2 停止，3 震动，强度为 0 到 100。默认 2 秒停止，可通过特性报告设置 1 到 10 秒。

Windows / Linux 桌面安装包及 Android APK 的完整依赖与打包步骤可分别参考 [build-client.yml](.github/workflows/build-client.yml) 和 [build-android.yml](.github/workflows/build-android.yml)。

### Android 客户端构建

准备 Go 1.26 或更高版本、JDK 17、Android SDK 37.1、NDK 27.2.12479018、Build Tools 36.0.0 和 Gradle 9.5.0。设置 `ANDROID_HOME` 后，在仓库根目录运行以下命令。

```bash
ANDROID_NDK_HOME="$ANDROID_HOME/ndk/27.2.12479018" bash scripts/build-android-aar.sh
(cd mobile/android && gradle :app:testDebugUnitTest :app:lintDebug :app:assembleDebug)
```

脚本在临时目录解析固定版本的移动工具，使用当前 [mobilecore](server/pkg/mobilecore) 源码生成 `mobile/android/app/libs/xdeskcore.aar`，保留服务端的 Go 模块文件。更新 Go 串流代码或切换分支后重新生成 AAR，以免 Kotlin 调用旧接口。

### 回归测试

在仓库根目录执行。Go 竞态检测需要启用 CGO 和本机编译工具链，Linux 原生 Viewer 还需 SDL2、FFmpeg 开发库和 pkg-config。启用 CGO 编译 Linux 被控端时需要 PipeWire 和 SPA 头文件，在 Ubuntu / Debian 上可安装 `libpipewire-0.3-dev`。各平台依赖可参考 [CI 工作流](.github/workflows/ci.yml)。

```bash
python3 scripts/sync-config.py --check
bash scripts/sync-icons.sh --check
python3 scripts/test-sync-config.py
python3 scripts/sync-motion.py --check
python3 scripts/check-i18n.py
(cd web && npm ci && npm run typecheck && npm test && npm run build)
(cd server && go vet ./... && go test -race -timeout=90s ./...)
(cd client/src-tauri && cargo test --locked --tests)
```

浏览器回归使用生产构建产物和本地模拟数据。请先在 Web 测试环境中安装 Playwright 和 Chromium。自定义浏览器路径可通过 `CHROMIUM_PATH` 指定。

```bash
(
  cd web || exit 1
  for suite in tests/*-ui.mjs tests/*-layout.mjs; do
    node --experimental-strip-types "$suite" || exit 1
  done
  XDESK_LAYOUT_DARK=1 node --experimental-strip-types tests/i18n-layout.mjs
)
```

### GitHub Actions 自动打包

推送到 `dev` 会运行 GitHub CI 和 Android 签名构建。推送版本标签后，[发布流水线](.github/workflows/release.yml)构建各端产物和 Docker 镜像。正式版通过 `Verified-From` 关联已验收的预览标签，高风险版本验齐产物后等待审批。Release 公开后才更新对应渠道的 Docker 浮动标签与客户端清单。详细规则见[工程规范与发布契约](docs/engineering-standards.md#4-运维升级与构建产物红线)。

桌面和 Android 均可在账号页的「更新渠道」设置中切换稳定版和预览版。稳定版只跟踪 GitHub 的正式发布，预览版也可接收更新的预发布版本。更新器按版本顺序升级，Android 还会检查已发布的构建号。

「账号 → 关于 XDesk」提供当前版本、项目源码和内置更新记录。正式构建仅展示正式版记录，预览构建同时展示预览版记录。准备新版本时，在 [config/release-history.json](config/release-history.json) 补上对应的中文更新内容与英文摘要。

- **服务端**（[.github/workflows/release-server.yml](.github/workflows/release-server.yml)）构建多架构 Docker 镜像，以及 Linux（amd64、arm64）、macOS（arm64）和 Windows（amd64）服务端程序。
- **Android**（[.github/workflows/build-android.yml](.github/workflows/build-android.yml)）通过 gomobile 生成双架构 `xdeskcore.aar`，再用 Gradle 打包。`dev` 和版本标签需要正式签名，手动构建可在签名密钥缺失时生成调试 APK。需要覆盖安装时请保持签名一致。
- **三端桌面客户端**（[.github/workflows/build-client.yml](.github/workflows/build-client.yml)）构建 Windows（`.exe`/`.msi`，内置 `xdesk-host.exe`、`xdesk-viewer.exe` 与 LGPL `ffmpeg.exe`）、macOS（`.dmg`）与 Linux（`.deb`/`.AppImage`，内置 `xdesk-host` 与 `xdesk-viewer`）安装包，推送版本标签时上传至 GitHub Release。

---

## 排查指南

<details>
<summary><b>展开查看串流画质、显卡编码、音频、剪贴板与多会话排查细节</b></summary>

- **视频码率与流量**　各画质档位的直连和中转目标见 [stream.json](config/stream.json) 的 `qualityKbps`。设置本机上限后，视频编码目标取线路档位和上限中的较低值。持续 2 Mbps 的视频每小时约用 900 MB，音频、重传和协议开销另计。关键帧可能造成短时流量峰值。
- **自适应码率**　开启 ABR 后，主机根据丢包、丢帧、往返延迟和队列积压调整码率，网络恢复后逐步回升。支持实时调节的编码器直接更新目标。Windows 物理屏和虚拟屏的 FFmpeg 直接硬编、Linux X11 的硬编及资源充足时的 libx264 会在旧画面继续输出时预热新进程，等到首个独立可解码的关键帧再切换。Wayland 优先在同一个 PipeWire 会话内调整 GStreamer 编码器。设备只允许单个编码会话、系统负载高或采集组件缺少动态调节能力时，仍可能因重开管道而短暂停顿。Windows 和 macOS 原生采集会在码率稳定跨档后重新计算编码分辨率。实际帧率受主机刷新率、硬件吞吐和网络状况影响。
- **浏览器声音与设备墙预览**：Web 端若被浏览器自动播放策略拦截静音，首次点击或触控远程画面会自动解除静音恢复声音（WS 中转音频需通过 HTTPS 或 `localhost` 访问）；macOS 被控端需授予「屏幕录制」权限。
- **智能鼠标**　选择“自动”后，被控端每 8 毫秒采样，检测到锁定立即切换，连续 40 毫秒检测到自由光标后解锁。原生查看器按 2 毫秒聚合相对移动，Web 默认 3 毫秒。以上为程序参数，实际延迟还取决于输入设备、网络、编解码和显示器。
- **常用快捷键**　Windows 和 Linux 原生查看器按 `Ctrl+Alt+L` 锁定或解锁鼠标，`Ctrl+Alt+V` 切换仅观看，`Ctrl+Shift+I` 查看性能，`F11` 或 `Ctrl+Alt+F` 切换全屏。macOS 对应 `⌃⌥L`、`⌃⌥V`、`⌘⇧I` 和 `⌃⌘F`。按 `Ctrl+Alt+Shift+L`（macOS 为 `⌃⌥⇧L`）恢复智能鼠标自动识别。Web 按 `Ctrl/Cmd+Shift+H` 收起或展开工具栏，`Ctrl/Cmd+Shift+I` 或 `O` 查看性能，`Ctrl+Alt+V` 切换仅观看。
- **设备详情**　Web、桌面和 Android 都可以点设备名称查看完整 ID、系统、显卡、显示规格及备注。远程更新超时后，从「更新渠道 → 重试更新」确认旧安装器已退出，再核对设备上报的版本。
- **远端快捷键**　Web 点「发送组合键」，Windows 和 macOS 查看器打开「操作」，Linux 按 `Ctrl+Alt+O`，Android 展开串流工具栏的「常用快捷键」。可用操作随被控端系统和权限变化。Android 的「显示与工具」可以刷新画面或将当前视频帧保存为 PNG。
- **Linux 原生查看器**　`Ctrl+Alt+O` 打开会话菜单，可按权限操作隐私黑屏、电源、刷新画面、本地截图、剪贴板、光标和 Cmd / Ctrl 键互换。`Ctrl+Alt+M` 切换连接模式，`Ctrl+Alt+D` 切换显示器，`Ctrl+Alt+Shift+M` 管理显示器（仅 Windows 主机），`Ctrl+Alt+C` 切换 4:4:4 文字模式，`Ctrl+Alt+1/2/3` 切换画质。
- **静态降帧检查**　Windows 和 macOS 原生采集、Linux X11 的 FFmpeg 采集在画面静止时目标约为 `1 FPS`，Windows FFmpeg 硬编完全静止时可能为 `0 FPS`。时钟、光标闪烁或移动窗口会触发更新。
- **Windows 显卡编码路径**：在「本机被控设置 → 视频编码偏好」可指定优先 AMD AMF / NVIDIA NVENC / Intel QSV。查看 `%APPDATA%\.xdesk\host.log` 中的 `[capture] active pipeline=` 确认实际路径。运行 `xdesk-gpu-check.exe`（加 `-hevc` 或 `-audio`）可单独压测原生 GPU 编码与 WASAPI 音频采集。
- **剪贴板**　Windows 和 macOS 查看器在「操作 → 剪贴板同步」中设置本次会话的同步范围，Linux 在会话菜单的「输入设置 → 剪贴板」中调整。桌面主机支持文本和 PNG 图片（上限 4 MiB），Linux 需 `wl-clipboard` 或 `xclip`。Web 自动同步下的 `Ctrl/Cmd+V` 和触屏软键盘的「粘贴」会等主机确认写入。写入失败、等待超过 6 秒或页面失焦时取消粘贴，避免误用旧内容。浏览器权限受限时可尝试 HTTPS。
- **多会话与日志关联**：使用连接时间与日志中的 `session=` 关联两端记录；单帧编码上限为 `32 MiB`。Windows 原生硬编支持多控制端共享同参数采集编码（可通过 `XDESK_DISABLE_SHARED_GPU=1` 关闭）。

</details>

---

## 开源协议

本项目基于 [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE) 开源。
