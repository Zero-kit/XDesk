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
  macOS（VideoToolbox + Cocoa）、Windows（MediaFoundation 硬解 + D3D11 NV12 Shader + WASAPI）、Linux（FFmpeg VA-API/NVDEC + SDL2）全部提供原生硬解串流窗口；内置网页端支持 WebRTC H.265 优先协商、WS 中继动态 H.265、独立 `Web Worker + OffscreenCanvas WebGL2` 解码渲染与 `AudioWorklet` 低抖动音频播放，打开浏览器即可远控。
- **设备墙与多端会话**
  设备卡片显示系统、显卡和可用的 CPU、内存数据。桌面预览按可见范围加载，触屏可点按预览右上角刷新。在「账号与安全」中可按设备名、系统和最近活跃时间识别并注销会话。
- **Android 控制与屏幕共享**
  手机上可通过触控板、虚拟按键或手柄操作远程桌面。开启屏幕共享并完成系统授权后，同账号的其他设备可观看 Android 屏幕。
- **多路径智能传输与优先级队列**
  支持 QUIC、WebRTC P2P、TURN 和单端口 WS 中转。服务端和被控端支持直连升级时，自动模式可先通过 WS 中转出画面，再在后台探测直连。WebRTC 具备异步 RTP Pacer，WS 中转隔离控制、音频和视频队列。
- **硬件编解码与自适应码率（ABR）**
  支持 Apple VideoToolbox、NVIDIA NVENC、AMD AMF、Intel QSV，支持 H.264 / H.265 / AV1（QUIC & WS 中转试验）；由被控端单环 ABR 结合 GCC/TWCC、RTCP 丢包与 1Hz 遥测在编码器上热调码率（不重启采集器），网络恢复后自动回满至当前画质上限；Windows 解码遇不兼容码流时自动回退 4:2:0 / H.264。
- **游戏与办公级输入体验**
  原生 Raw Input 1:1 追踪、3D 视角智能鼠标自动锁定/解锁、远端真实光标同步、跨平台 `Cmd / Ctrl` 自动互换、多显示器切换、双向剪贴板（文本 + PNG 图片）、Web 移动端触控手势与虚拟快捷键栏，以及双向麦克风音频透传。
- **双栏文件传输与断点续传**
  Web、Windows、macOS、Linux 的设备管理和串流菜单共用独立文件管理器。支持双向拖放、文件夹 ZIP 传输、上传断点续传、SHA-256 校验与任务重试，单个文件上限 512 MiB。
- **桌面文件剪贴板**
  Windows、macOS 和 Linux X11 可在文件管理器跨机复制与粘贴普通文件。复制时同步清单，目标系统读取文件剪贴板时传输内容。需要被控端开放文件传输权限。详见[跨端功能矩阵](docs/feature-matrix.md)。
- **性能监控、隐私与会话管理**
  Windows / macOS / Linux / Web 四端统一 shadcn 风格性能监控卡片（支持 `Ctrl/Cmd+Shift+I` 呼出）、主题同步与全局窗口位置记忆；支持桌面主机隐私黑屏和独立审计日志页；内置 WS 30 秒一次性短期票据（`/api/auth/ws-ticket`）、TURN RFC 8489 12h 动态临时凭证、会话注销即时断连与公网 TURN 私网隔离（`XDESK_TURN_DENY_PRIVATE`）。
- **单容器部署**
  服务端为纯 Go 单二进制，内嵌 Web 控制端、SQLite 数据库及与 HTTP 共用同端口的内置 STUN/TURN 中继；即使仅映射 1 个 TCP 端口（如 frp 穿透），也能通过该端口使用 WS 中转。

---

## 设备墙与串流操作

- **快速连接**　按 `Ctrl+K`（macOS 为 `⌘K`）搜索设备名、分组、备注、系统或显卡。用方向键选择设备，按 `Enter` 连接。选中支持相应工具的桌面主机时，按 `Shift+Enter` 打开文件管理，按 `Alt+Enter` 打开终端。
- **整理设备**　在设备操作菜单中选择「重命名」或「分组与备注」。输入框内按 `Enter` 保存，按 `Esc` 取消。当前分组的最后一台设备移出或被删除后，设备墙自动回到「全部」。
- **仅观看模式**　在设备卡片「连接」旁的下拉菜单中选择「仅观看」，或在串流内按 `Ctrl+Alt+V`（macOS 为 `⌃⌥V`）随时切换与恢复控制。进入后自动释放本地按键、触控拖拽与手柄状态，屏蔽输入与剪贴板发送，并保留多屏切换。
- Windows 和 macOS 原生 Viewer 在「操作 → 设备工具」中打开独立文件管理、远程终端或多屏与启动器。Linux 原生 Viewer 的对应快捷键依次为 `Ctrl + Alt + 4 / 5 / 6`，首帧显示后标题栏会短暂提示常用快捷键。这些入口由桌面客户端提供，打开工具时保留原有串流。
- Web 串流顶部的 XDesk 胶囊可水平拖动并记住位置，闲置后贴顶收起。点胶囊或按 `Ctrl / ⌘ + Shift + H` 展开，在「?」中查看快捷键。截图、模拟键入、传文件、打开文件管理和刷新画面后会收起更多工具。画质和帧率可以连续调整。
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
- **无线副屏**。在平板上打开 Web 入口，或在 Android 串流工具栏中点「无线副屏」。主机需有主屏，macOS 需支持虚拟显示并允许屏幕录制，Windows 可使用已有扩展屏，或按[虚拟显示器指南](docs/virtual-display.md)安装 VirtualDrivers VDD 并启用系统服务。Windows 分辨率取决于驱动。多个连接共用一块虚拟副屏，最后一个使用它的会话结束时会尝试移除本次临时创建的屏幕。已有屏幕保留。
- **应用与游戏**。先在被控桌面端「被控安全与无人值守 → 应用与游戏启动器」中添加应用绝对路径或 Steam App ID，最多 32 项。可直接选择本机应用、编辑、排序、测试启动，或扫描 Steam 库后勾选游戏。Windows 支持解析指向本地 EXE 的无参数快捷方式。Android 可从设备卡片直接启动。控制端只发送已列出的项目 ID，不能附加命令行参数。启动结果表示主机是否接受启动请求，进入桌面可确认应用状态。
- **命令行 Host**。也可设置环境变量 `XDESK_LAUNCHERS`，例如 `[{"name":"计算器","kind":"app","target":"/System/Applications/Calculator.app"},{"name":"Dota 2","kind":"steam","target":"570"}]`。Windows 使用本地 `.exe` 路径，Linux 使用绝对路径，macOS 支持 `.app`。游戏需已安装 Steam 并登录。仅添加可信目标，启动进程需要普通用户身份。

## Android 虚拟按键与指针

Android 客户端支持 Android 8.0（API 26）及以上版本，APK 包含 `arm64-v8a` 和 `x86_64`。屏幕共享为仅观看模式，Android 10 及以上可按系统和应用授权共享播放音频。

串流工具栏中选择「虚拟按键 → 显示按键」。按住 WASD 圆盘滑动可斜向移动，同时可按其他键。进入「编辑布局」后拖动位置，点按修改大小、键值或删除，最后点「保存」。支持 `CTRL+SHIFT+S` 等组合键及 `LMB`、`MMB`、`RMB` 鼠标键。游戏、办公和自定义方案按设备及横竖屏分别保存。

「指针大小」可选 60%、75%（默认）和 100%。该设置只调整触控板模式的本地指针，放大画面不会放大指针。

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
- 审计日志记录工具连接、切换、终端打开、退出和拒绝事件，不保存终端输入和输出。请同步更新服务端与被控端，确保权限检查、审计和有序传输生效。

## 平台与硬件支持

| 平台 | 控制端（Viewer） | 被控端（Host） | 视频硬编 / 硬解 | 音频 | 剪贴板 |
| --- | --- | --- | --- | --- | --- |
| **macOS** | 原生 Cocoa + VideoToolbox | ScreenCaptureKit + VideoToolbox | H.264 / H.265 | CoreAudio AudioQueue (Opus) | 文本 + 图片 |
| **Windows** | 原生 Win32 + D3D11 + MediaFoundation | DXGI + Hardware MFT / FFmpeg 硬编 | H.264 / H.265 / AV1（A / N / I 三卡） | WASAPI 回环与播放 (Opus) | 文本 + 图片 |
| **Linux** | 原生 SDL2 + FFmpeg | X11 / Wayland (PipeWire) + FFmpeg | VA-API / NVDEC 硬解（自动回退软解） | PulseAudio / SDL2 (Opus) | 文本 + 图片 |
| **Web 浏览器** | WebRTC + WebCodecs（Worker + WebGL2） | — | H.264 / H.265 / AV1（依赖浏览器） | WebRTC / AudioWorklet Opus | 文本 + 图片 |
| **Android** | 触控、虚拟按键、手柄 | 屏幕共享（仅观看） | MediaCodec，按设备能力选择 H.264 / H.265 | 串流播放、可选共享音频 | 文本 |

---

## 快速部署

### 方式一：Docker Compose（推荐）

在仓库根目录启动服务。默认从源码构建，数据库保存在宿主机的 `./data` 目录。

```bash
docker compose up -d --build
```

打开 `http://localhost:8080`，按向导创建首个管理员账号。其他设备填写可访问的服务器地址。首次启动时，服务端会生成 JWT 签名密钥并保存在 SQLite 中。若使用外部密钥，请通过 `XDESK_JWT_SECRET` 持续传入同一值。

使用预构建镜像时，在 [docker-compose.yml](docker-compose.yml) 中启用 `image: ghcr.io/zero-kit/xdesk-server:latest` 并移除 `build` 段，执行 `docker compose pull && docker compose up -d`。镜像支持 `linux/amd64` 和 `linux/arm64`。

测试环境可用 `ghcr.io/zero-kit/xdesk-server:dev` 跟踪最新预览版，或使用 `:0.6.2-dev.1` 这样的固定标签部署指定预览版。

#### 升级与数据备份

升级前建议先对 SQLite 数据库做一致性备份（避免直接拷贝运行中的 WAL 文件）：

```bash
sqlite3 data/xdesk.db ".backup data/xdesk.db.bak"
# 或先停止容器再备份整个 ./data 目录：
docker compose stop && cp -a data data.bak && docker compose up -d
```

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

客户端会尝试建立直连。仅转发 TCP 时，内置 STUN/TURN 的 UDP 入口无法通过这条隧道访问。直连失败时，客户端可通过同端口的 `/ws/relay` 中转。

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
| `XDESK_ADDR` | `:8080` | HTTP / WebSocket 监听地址 |
| `XDESK_DB_PATH` | `./data/xdesk.db` | SQLite 数据库路径 |
| `XDESK_JWT_SECRET` | 自动生成并持久化 | JWT 签名密钥（建议生产环境显式指定） |
| `XDESK_PUBLIC_HOST` | 留空 | 公网域名（含 DDNS）或公网 IPv4，启动时及每 5 分钟自动解析刷新 TURN Relay IP |
| `XDESK_TURN_PORT` | 跟随 `XDESK_ADDR` | 内置 STUN / TURN 容器内监听 UDP 端口 |
| `XDESK_TURN_PUBLIC_PORT` | 留空 | 对外下发的 STUN / TURN 端口覆盖（反代 / 端口映射场景使用） |
| `XDESK_TURN_MIN_PORT` / `XDESK_TURN_MAX_PORT` | `49152` / `49252` | TURN 中继 UDP 转发端口段 |
| `XDESK_DISABLE_TURN` | `false` | 设为 `true` 可停用内置 TURN |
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

桌面客户端和 Android 的手动构建工作流可通过 `server_url` 设置默认服务地址。桌面端登录页点击地址旁的铅笔图标可修改地址，按 `Enter` 保存并测试，按 `Esc` 取消。浏览器默认连接当前站点。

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
| 发布版本、Android 构建号、GitHub 更新仓库和桌面默认服务地址 | [config/release.json](config/release.json) |
| 文件传输上限、备用 STUN 地址、直连与中继码率（kbps）、采集初始码率、桌面主机和虚拟屏默认值 | [config/stream.json](config/stream.json) |

应用图标以 `client/src-tauri/icons/icon.png` 为源图。换图后安装 Pillow，执行 `bash scripts/sync-icons.sh`，将各端生成的图标与 `config/icons.sha256` 一起提交。日常构建只校验已提交的资源。

调整默认值后，在仓库根目录运行 `python3 scripts/sync-config.py`，将生成的源码、包清单及锁文件一起提交。已保存的用户设置优先。命令行 Host 的授权选项和移动端触控偏好由各端独立管理。

发布新版本时运行 `bash scripts/bump-version.sh 1.2.3`，将示例版本替换为目标版本，也支持 `1.2.3-rc.1`。版本变化时，脚本会同步各端版本并将 Android 构建号加一。重复执行相同版本会保留构建号。同版本重新发布 APK 时，可单独提高 `androidVersionCode`。发布标签使用 `v` 前缀，例如 `v1.2.3`。

### macOS 客户端构建

准备好 Xcode 命令行工具、Go、Node.js、npm、Rust、Cargo 和 Python 3。图标同步脚本需要当前 Python 环境安装 Pillow。首次构建或前端依赖变化后，先安装 Web 依赖。

```bash
(cd web && npm ci)
bash scripts/build-macos-app.sh
```

脚本会校验共享配置，构建内嵌 Web、原生 Host、Viewer 和 Tauri 客户端，生成 `bin/XDesk.app`。可用 `XDESK_SERVER_URL` 指定默认服务器，用 `CODESIGN_IDENTITY` 指定签名身份。脚本会自动查找本地签名证书，找不到时使用临时签名。

Windows / Linux 桌面安装包及 Android APK 的完整依赖与打包步骤可分别参考 [build-client.yml](.github/workflows/build-client.yml) 和 [build-android.yml](.github/workflows/build-android.yml)。

### 回归测试

在仓库根目录执行。Go 竞态检测需要启用 CGO 和本机编译工具链，Linux 原生 Viewer 还需 SDL2、FFmpeg 开发库和 pkg-config。各平台依赖可参考 [CI 工作流](.github/workflows/ci.yml)。

```bash
python3 scripts/sync-config.py --check
bash scripts/sync-icons.sh --check
python3 scripts/test-sync-config.py
python3 scripts/sync-motion.py --check
python3 scripts/check-i18n.py
(cd web && npm ci && npm run typecheck && npm test && npm run build)
(cd server && go vet ./... && go test -race -timeout=90s ./...)
(cd client/src-tauri && cargo check --tests && cargo test --lib)
```

浏览器回归使用生产构建产物和本地模拟数据。请先在 Web 测试环境中安装 Playwright 和 Chromium。自定义浏览器路径可通过 `CHROMIUM_PATH` 指定。

```bash
(
  cd web || exit 1
  for suite in desktop-update-interval-ui device-card-ui file-manager-ui i18n-layout inline-edit-layout server-upgrade-ui session-ui settings-ui stream-ui stream-upgrade-ui terminal-ui tooltip-ui; do
    node --experimental-strip-types "tests/$suite.mjs" || exit 1
  done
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

- **画质与自适应码率**　各画质档位的直连目标和中继上限见 [stream.json](config/stream.json) 的 `qualityKbps`。开启 ABR 后，主机根据丢包、丢帧、相对近期基线增加的延迟和传输拥塞调整码率。网络恢复后，码率逐步回升至当前画质上限。实际帧率还受主机刷新率限制。

- **浏览器声音与设备墙预览**：Web 端若被浏览器自动播放策略拦截静音，首次点击或触控远程画面会自动解除静音恢复声音（WS 中转音频需通过 HTTPS 或 `localhost` 访问）；macOS 被控端需授予「屏幕录制」权限。
- **实时切换连接模式与常用快捷键**：macOS 原生窗口可点击顶部状态栏或在菜单栏切换（`⌃⌘F` / `⌃⌥F` 全屏、`⌃⌥V` 仅观看、`⌘⇧I` 性能监控）；Windows 原生窗口可在顶部工具栏切换（`F11` / `Ctrl+Alt+F` 全屏、`Ctrl+Alt+V` 仅观看、`Ctrl+Shift+I` 性能监控）；Linux 原生窗口支持 `Ctrl+Alt+M` 切连接模式、`Ctrl+Shift+I` 性能监控、`F11` / `Ctrl+Alt+F` 全屏、`Ctrl+Alt+L` 锁定鼠标、`Ctrl+Alt+D` 切换显示器、`Ctrl+Alt+1/2/3` 切换画质；Web 串流页展开顶部控制栏即可切换（`Ctrl+Alt+V` / `⌃⌥V` 仅观看、`Ctrl/Cmd+Shift+I` 或 `O` 性能监控）。
- **静态降帧检查**：Windows 和 macOS 原生路径静止时目标约为 `1 FPS`，Windows FFmpeg 硬编路径完全静止时可能为 `0 FPS`；时钟、光标闪烁或移动窗口时会立刻恢复。
- **Windows 显卡编码路径**：在「本机被控设置 → 视频编码偏好」可指定优先 AMD AMF / NVIDIA NVENC / Intel QSV。查看 `%APPDATA%\.xdesk\host.log` 中的 `[capture] active pipeline=` 确认实际路径。运行 `xdesk-gpu-check.exe`（加 `-hevc` 或 `-audio`）可单独压测原生 GPU 编码与 WASAPI 音频采集。
- **剪贴板**：三端被控端均支持文本 + 图片（PNG，上限 4 MiB）同步（macOS `NSPasteboard`、Windows Win32 API、Linux `wl-clipboard` / `xclip`）。纯浏览器通过非 HTTPS 访问时受限于浏览器权限，可按 `Ctrl/Cmd+V` 发送或点击顶部「粘贴远端文本」接收。
- **多会话与日志关联**：使用连接时间与日志中的 `session=` 关联两端记录；单帧编码上限为 `32 MiB`。Windows 原生硬编支持多控制端共享同参数采集编码（可通过 `XDESK_DISABLE_SHARED_GPU=1` 关闭）。

</details>

---

## 开源协议

本项目基于 [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE) 开源。
