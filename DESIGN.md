# XDesk 架构与设计文档

> **XDesk** 是一款面向多端多系统的开源自建低延迟远程桌面与游戏串流系统，提供同账号自动同步、原生低延迟硬解、FPS 智能鼠标与跨端一致的 **shadcn/ui** 界面。

---

## 1. 核心原则与项目目标

1. **统一使用当前结构与协议**。安装过的服务端数据库通过启动时的版本迁移保留用户数据。业务代码使用当前数据库结构，跨端协议演进通过版本与能力协商保证兼容。
2. **完全开源可自建**：不依赖第三方商业账号或中继服务，所有信令、设备状态、STUN/TURN 与 WS 中继均由用户自行掌控。规划中的软件编码兜底 OpenH264 将默认从 Cisco 官方源按需下载并支持管理员配置离线镜像，下载与缓存复用均须通过随版本固定的可信摘要校验。见[串流性能优化计划](docs/stream-optimization-plan.md)。
3. **先接入自建服务器，再登录账号**。安装包可内置服务地址。其他设备可粘贴初始化向导提供的接入地址，测试成功后登录同一账号，自动同步名下设备。
4. **服务端 + Web 控制端同服务**：Go 服务端通过 `embed` 内嵌 Web 控制端静态资源，内置 `pion/turn` 与 `/ws/relay`，单二进制 / 单容器即可提供 API、信令、中继与浏览器远控入口。
5. **控制端 + 被控端同安装包**：基于 Tauri v2 的统一桌面客户端，通过 Go sidecar（`xdesk-host` / `xdesk-viewer`）同时承担控制端与被控端双重角色。
6. **多端多系统覆盖**：覆盖 Windows / macOS / Linux 桌面端、浏览器 Web 控制端，以及 Android 移动客户端（支持控制与屏幕共享）。
7. **FPS 智能鼠标**：被控端实时感知光标显隐与锁定状态，自动通知控制端在「相对鼠标（3D 视角）」与「绝对鼠标（桌面/背包菜单）」间毫秒级切换，配合高回报率微聚合与退出光标对齐。

---

## 2. 总体系统架构

整个项目收敛为 **3 个核心交付物**：

```mermaid
flowchart LR
    subgraph Server["交付物 1：xdesk-server（Go 单二进制 + 内嵌 Web 控制端）"]
        API["HTTP API（账号 / 设备 / 审计日志 / 鉴权）"]
        WS["WebSocket 信令（心跳 / SDP / ICE / QUIC 协商 / 预览图）"]
        TURN["内置 pion/turn（同端口 STUN / TURN 中继）"]
        WSR["/ws/relay（单端口 TCP 兜底中继）"]
        WEB["embed 静态资源（共享 Web 控制端）"]
        DB[("SQLite（modernc.org/sqlite）")]
        API --- DB
        WS --- API
    end

    subgraph Desktop["交付物 2：XDesk 统一桌面端（Tauri v2 + Go sidecar）"]
        UI["共享前端 UI（React + TS + Tailwind + WebCodecs）"]
        RUST["Tauri Rust 壳（托盘 / 权限 / 更新 / 本地文件 / IPC）"]
        HOST["xdesk-host（采集 / 硬编 / 注入 / 文件 / 终端）"]
        VIEWER["xdesk-viewer（原生硬解窗口：Cocoa / Win32 / SDL2）"]
        UI --- RUST
        RUST --- HOST
        RUST --- VIEWER
    end

    subgraph Android["交付物 3：XDesk Android 端（Kotlin + Compose + gomobile）"]
        AUI["Jetpack Compose UI（设备 / 审计 / 账号 / 串流 HUD）"]
        CORE["mobilecore.aar（复用 viewer + 投屏 host）"]
        AUI --- CORE
    end

    Browser["任意浏览器（Web 控制端）"]

    Browser -- "HTTPS / WSS" --> Server
    Desktop -- "HTTPS / WSS" --> Server
    Android -- "HTTPS / WSS" --> Server
    Browser <-- "WebRTC（P2P / TURN）或 /ws/relay" --> Desktop
    Desktop <-- "QUIC 直连 / WebRTC / /ws/relay" --> Desktop
    Android <-- "QUIC 直连 / WebRTC / /ws/relay" --> Desktop
```

### 交付物职责拆解

- **`xdesk-server`（Go 单二进制 / Docker，`linux/amd64` + `linux/arm64`）**
  - **连接入口**：HTTP、HTTPS、WS 和 WSS 默认共用一个 TCP 端口。支持离线生成自签名服务器证书或指定受信任证书链和私钥，客户端默认校验 HTTPS 身份。
  - **账号、设备与审计中心**：JWT 鉴权、用户注册/管理、设备归属校验、在线心跳、硬件元数据同步、预览图缓存与操作审计日志。
  - **SQLite 启动初始化**：空库使用完整结构，已支持的旧库按 `PRAGMA user_version` 在单事务内逐版本升级并校验必需表/字段/索引/触发器，详见[部署指南](docs/deployment.md#升级与数据备份)。容器以 UID 10001 运行，数据写入 `/app/data`。
  - **信令网关与中继**：转发 `rtc.*` / `quic.*` / `relay.request` 及设备远程指令；内置 `pion/turn`（同端口 TCP+UDP `:8080`，TURN 转发 UDP `49152-49252`）与单端口 TCP `/ws/relay` 中继。
  - **内嵌 Web 控制端**：通过 Go `embed` 打包共享前端静态产物，单二进制即可提供完整 Web 控制台与串流入口。
- **`XDesk` 统一桌面端（Tauri v2 Rust + Go sidecar）**
  - **Rust 外壳 (`client/src-tauri`)**：单实例管理、系统托盘、自更新、macOS 权限与签名、Windows 服务与虚拟显示器驱动（VDD）安装、窗口作用域的本地文件授权、本地回环 IPC。
  - **被控端 sidecar (`xdesk-host`)**：采屏、硬编（macOS ScreenCaptureKit + VideoToolbox；Windows DXGI / `gfxcapture` + AMF/NVENC/QSV/MFT；Linux X11/Wayland PipeWire + FFmpeg/GStreamer）、4 信号光标状态检测、输入注入、双向剪贴板、文件管理与远程终端。
  - **原生控制端 sidecar (`xdesk-viewer`)**：macOS Cocoa + VideoToolbox、Windows Win32 + D3D11 + MediaFoundation、Linux SDL2 + `libavcodec`（VA-API/NVDEC/软解），支持独立多屏窗口与工具窗口。
  - 平台权限、服务凭据、隐私恢复进程、采集控制与剪贴板/文件落盘实现细节见[平台实现与剪贴板细节](docs/platform-implementation.md)。
- **`XDesk` Android 端（Kotlin + Jetpack Compose + `gomobile`）**
  - 通过 `server/pkg/mobilecore` 打包为 `xdeskcore.aar`（`arm64` + `amd64`）。
  - 控制端支持触控板/直触、虚拟按键、手柄、画质/多屏切换与仅观看模式；被控端支持 MediaProjection 屏幕共享（仅观看模式）。

---

## 3. 传输与协议设计

采用 **「QUIC 直连 → WebRTC（P2P/TURN）→ `/ws/relay` 单端口中转」** 三级传输链路，并支持中转快速建连与后台无感直连升级（详见 [docs/p2p-transport-architecture.md](docs/p2p-transport-architecture.md)）。后续演进采用**双轨策略**（弱网/跨公网/Web 走 WebRTC RTP；好网/局域网原生高画质保留 QUIC `qstream`；建连选轨与防抖降级切换），详见[串流性能优化计划](docs/stream-optimization-plan.md)。

### 3.1 控制面信令（WebSocket over TLS）

信令连接使用单次有效的短期票据，按账号和服务端限制未用票据数量；信令队列满时关闭慢连接，由客户端重新建连。

- `device.register` / `device.heartbeat`：设备注册、在线状态、显示器列表与编码能力上报。
- `quic.offer` / `quic.answer`：原生客户端/Android 局域网与公网双栈 QUIC 直连（ALPN `xdesk-quic`）。
- `rtc.offer` / `rtc.answer` / `rtc.ice`：WebRTC P2P / TURN 会话协商。
- `relay.request`：单端口 TCP `/ws/relay` 兜底中转（支持桌面串流、`workspace`、`files`、`terminal`、`port_forward` 模式）。

### 3.2 媒体通道

- **视频**：优先 H.265 / AV1，H.264 兜底；禁用 B 帧，按需支持 H.264 4:4:4 清晰文字模式与自适应码率（ABR）。AV1 与 HDR10 均以两端实际能力协商为准，不满足时自动回到 SDR / 兼容编码。
- **音频**：Opus 实时传输（Windows WASAPI、macOS CoreAudio、Linux PulseAudio/SDL2、Web AudioWorklet）。
- **积压恢复与采集控制**：WebRTC 发包节奏与积压恢复见[串流恢复对照测试](docs/stream-recovery.md#发送端积压)；Wayland 采集管道、帧率/编解码协商与组合键/手柄细节见[平台实现与剪贴板细节](docs/platform-implementation.md)。

### 3.3 双路数据通道（WebRTC DataChannel / QUIC Streams / WS Relay）

| 通道 | 可靠性 | 用途 |
| :--- | :--- | :--- |
| `input-rt` | 非有序、不可靠 | 鼠标相对位移 $(\Delta x, \Delta y)$、带序号的绝对移动、滚轮、手柄高频状态（紧凑二进制帧） |
| `ctrl-reliable` | 有序、可靠 | 键盘 Down/Up、绝对坐标点击、剪贴板、智能鼠标状态、显示器切换、`Ctrl+Alt+Del`、文件/终端协议 |

绝对移动与定位点击按[信令与控制协议](docs/p2p-transport-architecture.md#信令与控制协议)共享序号，旧移动不会覆盖新点击的位置；相对移动保持 5 字节。文件/图片剪贴板与被控端文件落盘策略见[平台实现与剪贴板细节](docs/platform-implementation.md#4-剪贴板与文件落盘)。

---

## 4. 「智能鼠标」设计

1. **被控端 4 信号检测（Windows）**：`GetCursorInfo()` 显隐检测（主信号）、`GetClipCursor()` 裁剪区域检测（辅助）、中心复位检测（兜底 1）、透明光标 Alpha 检测（兜底 2）。
2. **非对称防抖**：自由态 → 锁定态 0ms 立即生效；锁定态 → 自由态 30~50ms 防抖并附带远端坐标 `(x, y)`。
3. **控制端响应**：桌面原生端启用 Raw Input（`WM_INPUT` / macOS `CGEvent` delta）与退出光标对齐；Web 端通过 `requestPointerLock({ unadjustedMovement: true })` + `Keyboard Lock API` 适配浏览器沙盒。
4. **仅观看模式（View-Only）**：进入时自动释放已按住的键鼠/手柄状态，屏蔽输入与剪贴板发送，保留多屏切换与观察能力；Web 串流默认保留本机指针，可按需切换远端光标。
5. **输入结束与切屏恢复**：关窗、失焦、切换显示器或断线时释放待发与已按住的输入。各平台光标采集与防抖细节见[平台实现与剪贴板细节](docs/platform-implementation.md#3-桌面采集wayland-与光标实现)。

---

## 5. 页面与功能规划

### 5.1 核心产品原则

- **界面语言**：默认跟随系统，可在登录页和主界面选择简体中文或英语，详见 [docs/i18n.md](docs/i18n.md)。
- **同账号直接连接**　桌面端首次设置时明确授权后，登录同一服务器和账号的设备可直接连接。选择「仅控制其他电脑」时本机不接受远程控制。旧主机尚未为当前服务器和账号授权时，在本机确认用途前保持离线。跨账号协助需要一次性协助码和本机确认。详见[端点身份认证](docs/p2p-transport-architecture.md#端点身份认证)。
- **首次接入**：Web 连接当前站点；桌面和 Android 通过 `/api/health` 检查后保存地址，省略协议时默认 HTTPS。详见[新手指引](docs/onboarding.md#21-入口与触发时机)。
- **服务器证书**：桌面和 Android 的「忽略 HTTPS 证书校验」默认关闭，开启后仅对指定 HTTPS 服务地址生效，不影响客户端自更新校验。
- **隐私模式与远程电源**：隐私模式通过独立恢复进程保护本机显示与输出音量；远程重启/关机校验命令 ID 并先恢复本地资源，详见[平台实现与剪贴板细节](docs/platform-implementation.md#2-隐私模式电源操作与进程生命周期)。

### 5.2 页面与模块职责

| 模块 | 适用端 | 核心职责 |
| :--- | :--- | :--- |
| **我的设备 (`DevicesPage` / `DevicesScreen`)** | Web + 桌面 + Android | 设备卡片、在线筛选、星标收藏、分组/备注、预览图刷新、**控制模式 / 仅观看**连接、WOL 唤醒、远程重启/关机/更新、快捷打开工具窗口 |
| **独立工具窗口 (`workspace` / `files` / `terminal`)** | Web + 桌面 | 多屏与远程应用启动台、双栏文件管理（断点续传/校验）、多标签远程终端（xterm） |
| **端口转发 (`port_forward`)** | 仅桌面端 | 管理后台 TCP / UDP 转发规则，默认监听 `127.0.0.1`，可按规则显式监听 `0.0.0.0`。被控端单独开放转发权限并校验目标 |
| **串流悬浮 HUD (`StreamHudBar` / 原生栏 / `StreamHudOverlay`)** | Web + 桌面 + Android | 实时性能胶囊、仅观看切换、画质/帧率/4:4:4、智能鼠标/光标模式、多屏与虚拟屏管理、声音/剪贴板、快捷组合键、断线重连。Web 与原生桌面提供隐私黑屏及串流电源操作；Android 提供常用按键与组合键 |
| **串流与输入 (`StreamInputPage`)** | Web + 桌面 | 默认画质/帧率/编码、鼠标模式、声音与剪贴板同步偏好（按设备记住上次串流偏好） |
| **本机被控 (`LocalHostPage`)** | 仅桌面端 | 允许反控总开关、开机自启服务、macOS 权限与签名、Windows 虚拟屏（VDD）驱动、硬件编码器、端口转发白名单、连接中浮标开关与共享配置 |
| **操作日志 (`AuditLogsPage` / `AuditLogsScreen`)** | Web + 桌面 + Android | 登录会话、远程连接/断开、工具调用（文件/终端/端口转发）、远程更新任务与远控指令审计追踪 |
| **使用指引 (`OnboardingPage` / `UsageGuide`)** | Web + 桌面 + Android | 首次初始化、分端环境体检/浏览器自检、场景推荐、免串流工具与权限边界、快捷键/手势速查、FAQ 与诊断 |
| **账号与安全 (`AccountPage` / `AccountScreen`)** | Web + 桌面 + Android | 修改密码、会话踢下线、客户端更新检测、管理员设置。Android 提供开放注册、公网地址和 TURN 端口；用户管理、外置 STUN/TURN、中继测活和服务端升级由 Web / 桌面管理页提供 |

---

## 6. 设计规范与仓库结构

### 6.1 视觉与组件规范（shadcn/ui）

- **统一风格**：全端遵循 **shadcn/ui** 极简中性 Zinc 风格（1px 边框、克制圆角、浅色/深色/跟随系统三态切换）。
- **Web 端**：采用 **Radix Primitives**（`Select` / `DropdownMenu` / `Dialog` / `Tooltip` / `Switch`）+ `clsx` + `class-variance-authority` 与标准 CSS 语义变量。
- **全屏串流 HUD**：统一保持**深色半透明毛玻璃浮层**（启用 `hud-*` 语义 Token）。
- **跨端一致性**：Web、Windows/macOS/Linux 原生查看器、Android Compose 对齐同一套 Zinc 色板、控件风格与快捷键表；主窗口主题变化同步至已打开窗口。

### 6.2 技术栈

- **服务端**：Go 1.26+、`gorilla/websocket`、`pion/webrtc/v4`、`pion/turn/v4`、`quic-go`、`modernc.org/sqlite`（纯 Go 免 CGO）、`embed` 内嵌前端。
- **共享前端**：React 18 + TypeScript + Vite + Tailwind CSS + **Radix Primitives** + `clsx` + `class-variance-authority`、`lucide-react`、`@xterm/xterm`。
- **桌面壳**：Tauri v2（Rust）+ Go sidecar（`xdesk-host` / `xdesk-viewer`）。
- **Android 端**：Kotlin + Jetpack Compose Material3 + OkHttp + Coroutines + `kotlinx.serialization` + `gomobile`（`xdeskcore.aar`）。

### 6.3 实际仓库结构

```text
XDesk/
├── DESIGN.md                     # 架构与设计文档（本文件）
├── README.md                     # 快速部署、本地构建与运维指南
├── docker-compose.yml            # xdesk-server 单容器编排（含 STUN/TURN 端口）
├── .dockerignore                 # Docker 构建上下文过滤
├── config/                       # 版本、发布记录（release-history.json）、串流默认值和图标校验
├── site/                         # 产品站点和发布页面素材
├── design/                       # 共享动效令牌（motion.json）
├── docs/                         # 专题文档（架构、平台细节、性能与恢复、使用指南、工程规范）
├── scripts/                      # 版本同步、图标校验、本地构建与 Release Notes 生成
├── server/                       # Go 后端、Agent、原生 Viewer 与 gomobile 核心
│   ├── Dockerfile                # 多阶段构建
│   ├── cmd/                      # xdesk-server / xdesk-host / xdesk-viewer / xdesk-gpu-check
│   ├── internal/                 # auth / displayprotocol / fileclipboard / hostagent / iceconfig / messages /
│   │                             # portforward / product / qstream / relay / rtcmedia / signaling / store / stream / viewer / webui
│   └── pkg/mobilecore/           # gomobile 封装（供 Android 复用）
├── web/                          # 共享前端（同时供 Server 内嵌与 Tauri 打包）
├── client/src-tauri/             # Tauri v2 统一桌面端外壳
├── mobile/android/               # Android 原生客户端（Jetpack Compose）
└── .github/workflows/            # CI、三端桌面安装包、服务端二进制/Docker、Android APK 工作流
```

`hostagent` 与 `mobilecore` 共用 `qstream` 的 QUIC 监听和 `rtcmedia` 的 WebRTC 媒体配置与连接工厂。官网清单、Windows MSI 安装动作、CI 门禁与 macOS 签名详情见[本地构建与发布](docs/development.md#官网安装包与发布契约)。

---

## 7. 演进中与路线图

1. **串流性能与进程内零拷贝管线重构**：按双轨传输（WebRTC RTP + QUIC `qstream`）、进程内零拷贝硬件编码（Windows/Linux 采用纯 LGPL 动态库版 `libavcodec` 统一调用 NVENC/AMF/QSV/VAAPI，按需为 NVIDIA 扩展 MIT `NvEncoderD3D11` RFI 插件，OpenH264 软编兜底）与恢复机制推进；Linux 原生 `xdesk-viewer` 的 `libavcodec` 硬件解码继续保留。完整计划见[串流性能优化计划](docs/stream-optimization-plan.md)。
2. **协作与安全扩展**：评估临时分享链接（免登录 Web 协作/仅观看）和账号 TOTP 2FA。
3. **生态覆盖**：探索 iPad / iOS 控制端适配（Safari WebCodecs 专项优化或基于 `gomobile` 复用核心层）。

## 8. 专题文档索引

### 面向用户与部署者

| 文档 | 内容 |
| --- | --- |
| [使用指南与排查](docs/user-guide.md) | 设备墙、串流操作、虚拟屏、多屏与启动器、Android 手势、手柄与故障排查 |
| [部署指南](docs/deployment.md) | Docker Compose、TLS、反代、环境变量、升级与数据备份 |
| [虚拟显示器](docs/virtual-display.md) | 虚拟屏的配置、使用和排查 |
| [新手指引与安装包体验](docs/onboarding.md) | 全 5 端首次初始化、使用指引与环境体检、安装包视觉与统一更新体验 |

### 架构、协议与平台实现

| 文档 | 内容 |
| --- | --- |
| [P2P 与传输层架构](docs/p2p-transport-architecture.md) | 传输架构、通道选择、信令与控制协议 |
| [平台实现与剪贴板细节](docs/platform-implementation.md) | Windows 服务权限、隐私恢复、采集控制、光标处理、剪贴板与文件落盘 |
| [设备更新管理](docs/update-channel-policy.md) | 渠道策略、静态清单与持久化远程安装任务 |
| [用户偏好与规则同步](docs/user-preferences-sync.md) | 账号级偏好、设备星标、端口转发规则模板与移动端按键方案云同步 |
| [本地端口转发](docs/port-forward.md) | 桌面端本地 TCP / UDP 端口转发页面、权限模型与生命周期契约 |
| [跨端功能矩阵](docs/feature-matrix.md) | 各端能力、交互入口和快捷键 |

### 性能、工程与发布

| 文档 | 内容 |
| --- | --- |
| [串流性能优化计划](docs/stream-optimization-plan.md) | 全平台低延迟、弱网恢复、双轨传输与进程内零拷贝编码演进计划 |
| [串流性能 Phase 0 审计报告](docs/streaming-perf-audit.md) | 各平台现有编码参数与解码/渲染路径逐项代码审计清单 |
| [串流性能测试](docs/stream-performance.md) | 性能测试条件、采样方法与码率/流量基线 |
| [串流恢复](docs/stream-recovery.md) | 弱网、断流和恢复场景对照测试 |
| [本地构建与发布](docs/development.md) | 本地构建、CI、官网、Windows MSI 与 macOS 签名契约 |
| [工程规范与发布契约](docs/engineering-standards.md) | 工程评审、预览验收、正式版公开及审批门禁 |
| [中英文界面](docs/i18n.md) | 各端语言资源与维护规则 |
| [串流控件动效](docs/motion.md) | 跨端动效令牌与同步方式 |
