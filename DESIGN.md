# XDesk 架构与设计文档

> **XDesk** 是一款面向多端多系统的开源自建低延迟远程桌面与游戏串流系统，提供「零配置账户同步」「原生硬解低延迟」「FPS 智能鼠标」与跨端一致的 **shadcn/ui** 极简交互体验。

---

## 1. 核心原则与项目目标

1. **不考虑历史兼容（核心原则）**：协议、存储结构、配置格式、更新清单和 UI 样式一律优先追求清晰、统一、简洁，**不背负旧版本兼容包袱，不保留过时的兼容分支或双轨逻辑**。迭代过程中若出现更合理的设计，直接迁移至新结构并清理旧代码。
2. **完全开源可自建**：不依赖第三方商业账号或中继服务，所有信令、设备状态、STUN/TURN 与 WS 中继均由用户自行掌控。
3. **零配置、只登账号**：编译客户端安装包时可内置默认服务地址；安装打开后登录账号即可自动注册本机并同步名下设备，点击即连（同时支持在登录页随时修改服务地址）。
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
  - **连接入口**：HTTP、HTTPS、WS 和 WSS 默认共用一个 TCP 端口。每个部署可离线生成独立的自签名服务器证书，也可指定受信任的证书链和私钥。客户端默认校验 HTTPS 服务器身份，公网部署建议只开启 HTTPS 和 WSS。
  - **账号、设备与审计中心**：JWT 鉴权、用户注册/管理、设备归属校验、在线心跳、硬件元数据同步、预览图缓存与操作审计日志。
  - **信令网关**：转发 `rtc.offer` / `rtc.answer` / `rtc.ice` / `quic.offer` / `quic.answer` / `relay.request` 及设备远程指令。
  - **内置 STUN/TURN 与 `/ws/relay` 中继**：默认与 HTTP 共用同端口（TCP+UDP `:8080`，TURN 转发 UDP `49152-49252`）；内置 `pion/turn` 支持 Peer IP 过滤；仅 TCP 可达网络（如单端口 `frp`）下自动降级为 `/ws/relay`（优先级队列 + 心跳保活）。
  - **内嵌 Web 控制端**：通过 Go `embed` 打包共享前端静态产物，单二进制即可提供完整 Web 控制台与串流入口。
- **`XDesk` 统一桌面端（Tauri v2 Rust + Go sidecar）**
  - **Rust 外壳 (`client/src-tauri`)**：单实例管理、系统托盘、自更新、macOS 权限与签名、Windows 服务与虚拟显示器驱动（VDD）安装、窗口作用域的本地文件授权、本地回环 IPC。
  - **被控端 sidecar (`xdesk-host`)**：采屏、硬编（macOS ScreenCaptureKit + VideoToolbox；Windows DXGI / `gfxcapture` + AMF/NVENC/QSV/MFT；Linux X11/Wayland PipeWire + FFmpeg）、4 信号光标状态检测、输入注入、双向剪贴板、文件管理与远程终端。
  - **Windows 被控服务文件权限**。服务日志位于 `%ProgramData%\XDesk-Service-Logs`，访问权限限定为系统和管理员。桌面会话描述文件 `host-sessions.json` 在交互用户的配置目录发布，访问权限限定为该用户和系统。
  - **原生控制端 sidecar (`xdesk-viewer`)**：macOS Cocoa + VideoToolbox、Windows Win32 + D3D11 + MediaFoundation、Linux SDL2 + FFmpeg（VA-API/NVDEC/软解），支持独立多屏窗口与工具窗口。
- **`XDesk` Android 端（Kotlin + Jetpack Compose + `gomobile`）**
  - 通过 `server/pkg/mobilecore` 打包为 `xdeskcore.aar`（`arm64` + `amd64`）。
  - 控制端支持触控板/直触、虚拟按键、手柄、画质/多屏切换与仅观看模式；被控端支持 MediaProjection 屏幕共享（仅观看模式）。

---

## 3. 传输与协议设计

采用 **「QUIC 直连 → WebRTC（P2P/TURN）→ `/ws/relay` 单端口中转」** 三级传输链路，并支持中转快速建连与后台无感直连升级（详见 [docs/p2p-transport-architecture.md](docs/p2p-transport-architecture.md)）：

### 3.1 控制面信令（WebSocket over TLS）
- `device.register` / `device.heartbeat`：设备注册、在线状态、显示器列表与编码能力上报。
- `quic.offer` / `quic.answer`：原生客户端/Android 局域网与公网双栈 QUIC 直连（ALPN `xdesk-quic`）。
- `rtc.offer` / `rtc.answer` / `rtc.ice`：WebRTC P2P / TURN 会话协商。
- `relay.request`：单端口 TCP `/ws/relay` 兜底中转（支持桌面串流、`workspace`、`files`、`terminal`、`port_forward` 模式）。

### 3.2 媒体通道
- **视频**：优先 H.265 / AV1，H.264 兜底；禁用 B 帧，按需支持 H.264 4:4:4 清晰文字模式与自适应码率（ABR）。AV1 以两端实际能力为准。HDR10 需通过采集、转换、HEVC Main10 编解码和显示能力检查，不满足时回到 SDR。
- XDesk 信令和媒体封装只维护当前格式，各端配套部署。用字段、长度、序号及编解码能力校验输入。
- **音频**：Opus 实时传输（Windows WASAPI、macOS CoreAudio、Linux PulseAudio/SDL2、Web AudioWorklet）。

### 3.3 双路数据通道（WebRTC DataChannel / QUIC Streams / WS Relay）
| 通道 | 可靠性 | 用途 |
| :--- | :--- | :--- |
| `input-rt` | 非有序、不可靠 | 鼠标相对位移 $(\Delta x, \Delta y)$、带序号的绝对移动、滚轮、手柄高频状态（紧凑二进制帧） |
| `ctrl-reliable` | 有序、可靠 | 键盘 Down/Up、绝对坐标点击、剪贴板、智能鼠标状态、显示器切换、`Ctrl+Alt+Del`、文件/终端协议 |

绝对移动与定位点击按[信令与控制协议](docs/p2p-transport-architecture.md#信令与控制协议)共享序号。旧移动不会覆盖新点击的位置。相对移动保持 5 字节。

**桌面文件剪贴板**。macOS 在同一个原生线程执行文件剪贴板的发布和读取。两端支持时，复制普通文件只发送名称、大小和临时 ID。目标系统读取文件剪贴板时再请求内容，通过可靠控制通道分片发送，接收端校验 SHA-256 后提供临时文件路径。被控端须开启「允许文件管理与传输」，仅观看模式停用文件剪贴板。当前适配 Windows、macOS 和 Linux X11。Wayland 下依赖桌面和文件管理器的 XWayland 剪贴板桥接。每次最多 32 个普通文件，受现有文件传输大小上限约束。

---

## 4. 「智能鼠标」设计

1. **被控端 4 信号检测（Windows）**：`GetCursorInfo()` 显隐检测（主信号）、`GetClipCursor()` 裁剪区域检测（辅助）、中心复位检测（兜底 1）、透明光标 Alpha 检测（兜底 2）。
2. **非对称防抖**：自由态 → 锁定态 0ms 立即生效；锁定态 → 自由态 30~50ms 防抖并附带远端坐标 `(x, y)`。
3. **控制端响应**：
   - 桌面原生端：启用 Raw Input（`WM_INPUT` / macOS `CGEvent` delta）、2~4ms 高回报率微聚合、退出锁定时自动对齐远端光标。
   - Web 端：通过 `requestPointerLock({ unadjustedMovement: true })` + `Keyboard Lock API` 适配浏览器沙盒。
4. **仅观看模式（View-Only）**：支持从设备卡下拉菜单或会话内快捷键切换，进入时自动释放已按住的键鼠/手柄状态，屏蔽所有输入与剪贴板发送，保留多屏切换与观察能力。Web 串流默认保留本机指针，用户可在观看设置里选择远端光标。
5. **输入结束与恢复**：关窗前通过当前连接释放已按住的输入。失焦、切换显示器或断线时清除待发位移和触控手势。Web 端申请锁定指针时暂停绝对定位，授权点击由本机处理。

---

## 5. 页面与功能规划

### 5.1 核心产品原则
- **界面语言** 默认跟随系统，可在登录页和主界面选择简体中文或英语，详见 [docs/i18n.md](docs/i18n.md)。
- **同账号免确认直连**：同一账号名下设备默认互信，通过「本机被控」单向总开关控制是否允许被反控。
- **零配置登录页**：Web 连接当前站点。桌面和 Android 使用内置服务地址，允许在登录页修改。仅输入主机名或 IP 时默认使用 HTTPS，显式填写 `http://` 可连接允许明文访问的服务器。切换前通过 `/api/health` 检查服务和注册状态，验证成功后保存地址并应用检测结果。
- **服务器证书**：桌面和 Android 登录页的「忽略 HTTPS 证书校验」默认关闭。开启后仅对指定的 HTTPS 服务地址生效。关闭并测试保存成功后，新连接恢复正常校验。该设置不影响客户端自更新的证书和下载来源校验。

隐私模式同时管理本机显示和输出音量。启用前把原状态交给独立恢复进程，Host 异常退出后由恢复进程按目标重试恢复。隐私启用期间暂停设备预览采集，恢复动作使用独立互斥锁，信令会话可继续处理。

### 5.2 页面与模块职责
| 模块 | 适用端 | 核心职责 |
| :--- | :--- | :--- |
| **我的设备 (`DevicesPage` / `DevicesScreen`)** | Web + 桌面 + Android | 设备卡片、在线筛选、星标收藏、分组/备注、预览图刷新、**控制模式 / 仅观看**连接、WOL 唤醒、远程重启/关机/更新、快捷打开工具窗口 |
| **独立工具窗口 (`workspace` / `files` / `terminal`)** | Web + 桌面 | 多屏与远程应用启动台、双栏文件管理（断点续传/校验）、多标签远程终端（xterm） |
| **端口转发 (`port_forward`)** | 仅桌面端 | 管理后台 TCP 转发规则，默认监听 `127.0.0.1`，可按规则显式监听 `0.0.0.0`。被控端单独开放转发权限并校验目标 |
| **串流悬浮 HUD (`StreamHudBar` / 原生栏 / `StreamHudOverlay`)** | Web + 桌面 + Android | 实时性能胶囊、仅观看切换、画质/帧率/4:4:4、智能鼠标/光标模式、多屏与虚拟屏管理、声音/剪贴板、快捷组合键、断线重连。Web 与原生桌面查看器提供隐私黑屏及串流电源操作。Android 串流 HUD 提供常用按键与组合键，重启和关机从设备页发起 |
| **串流与输入 (`StreamInputPage`)** | Web + 桌面 | 默认画质/帧率/编码、鼠标模式、声音与剪贴板同步偏好（并支持按设备记住上次串流偏好） |
| **本机被控 (`LocalHostPage`)** | 仅桌面端 | 允许反控总开关、开机自启服务、macOS 权限与签名、Windows 虚拟屏（VDD）驱动、硬件编码器、端口转发白名单、连接中浮标开关与共享配置 |
| **操作日志 (`AuditLogsPage` / `AuditLogsScreen`)** | Web + 桌面 + Android | 登录会话、远程连接/断开、工具调用（文件/终端/端口转发）、远程更新任务与远控指令审计追踪 |
| **使用指引 (`OnboardingPage` / `UsageGuide`)** | Web + 桌面 + Android | 首次初始化、分端环境体检/浏览器自检、场景推荐、免串流工具与权限边界、快捷键/手势速查、FAQ 与诊断 |
| **账号与安全 (`AccountPage` / `AccountScreen`)** | Web + 桌面 + Android | 修改密码、会话踢下线、客户端更新检测、管理员设置。Android 提供开放注册、公网地址和 TURN 端口；用户管理、外置 STUN/TURN、中继测活和服务端升级由 Web / 桌面管理页提供 |

---

## 6. 设计规范与仓库结构

### 6.1 视觉与组件规范（shadcn/ui）
- **统一风格**：全端遵循 **shadcn/ui** 极简中性 Zinc 风格（清晰的 1px 边框、克制圆角、明确对比度、浅色/深色/跟随系统三态切换）。
- **Web 端实现目标**：采用 **Radix Primitives**（`Select` / `DropdownMenu` / `Dialog` / `Tooltip` / `Switch`）+ `clsx` + `class-variance-authority` 与标准 CSS 语义变量（`--background` / `--foreground` / `--card` / `--muted` / `--border` / `--ring` / `--destructive` / `--radius`），避免原生 `<select>` / `<checkbox>` 穿帮与硬编码色值。
- **全屏串流 HUD**：统一保持**深色半透明毛玻璃浮层**（启用 `hud-*` 语义 Token），避免浅色模式下在深色远程画面上出现刺眼实色白条。
- **跨端一致性**：Web、Windows/macOS 原生查看器、Android Compose 对齐同一套 Zinc 色板、单色 Switch、柔红危险按钮、圆角层级与快捷键表；主窗口主题变化应同步至已打开窗口。

### 6.2 技术栈
- **服务端**：Go 1.24+、`gorilla/websocket`、`pion/webrtc/v4`、`pion/turn/v4`、`quic-go`、`modernc.org/sqlite`（纯 Go 免 CGO）、`embed` 内嵌前端。
- **共享前端**：React 18 + TypeScript + Vite + Tailwind CSS + **Radix Primitives**（`Select` / `Checkbox` / `Switch`）+ `clsx` + `class-variance-authority` + 标准 shadcn CSS 变量、`lucide-react`、`@xterm/xterm`。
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
├── docs/                         # 专题文档（P2P 架构、功能矩阵、虚拟屏、断流恢复、stream-performance.md）
├── scripts/                      # 版本同步、图标校验、本地构建与 Release Notes 生成
├── server/                       # Go 后端、Agent、原生 Viewer 与 gomobile 核心
│   ├── Dockerfile                # 多阶段无宿主机污染构建
│   ├── cmd/
│   │   ├── xdesk-server/         # 主服务（embed Web + API + 信令 + 内置 TURN + WS 中继）
│   │   ├── xdesk-host/           # 被控端 sidecar
│   │   ├── xdesk-viewer/         # 原生硬解控制端 sidecar
│   │   └── xdesk-gpu-check/      # 硬件编码能力探测工具
│   ├── internal/                 # auth / displayprotocol / fileclipboard / hostagent / iceconfig / messages /
│   │                             # portforward / product / qstream / relay / rtcmedia / signaling / store / stream / viewer / webui
│   └── pkg/mobilecore/           # gomobile 封装（供 Android 复用）
├── web/                          # 共享前端（同时供 Server 内嵌与 Tauri 打包）
│   └── src/
│       ├── components/           # AppShell / CommandPalette / devices / stream / host / account / ui.tsx
│       ├── hooks/                # 串流、输入、音频、菜单定位、无头会话、远程更新、端口转发 Hooks
│       ├── i18n/                 # 中英双语目录
│       ├── lib/                  # API、传输、更新器、文件传输、端口转发、产品常量
│       └── pages/                # 登录、设备、串流、工具窗口、端口转发、本机被控、审计日志、使用指引、账号
├── client/src-tauri/             # Tauri v2 统一桌面端外壳
│   ├── installer-assets/         # 浅色极简 DMG / NSIS / WiX / Linux .desktop 与 AppStream 素材
│   └── src/                      # config / host_manager / host_sessions / local_files / local_ipc /
│                                 # macos_permissions / port_forward / system_ops / tool_window / tray /
│                                 # updater / viewer_window / virtual_display
├── mobile/android/               # Android 原生客户端（Jetpack Compose）
└── .github/workflows/            # CI、三端桌面安装包、服务端二进制/Docker、Android APK 工作流
```

`hostagent` 与 `mobilecore` 共用 `qstream` 的 QUIC 监听和 `rtcmedia` 的 WebRTC 媒体配置与连接工厂。Android 串流 HUD 按状态、操作、抽屉、悬浮按钮和显示面板拆分。

---

## 7. 演进路线图

1. **协作与安全扩展**：评估临时分享链接（免登录 Web 协作/仅观看）、账号 TOTP 2FA、以及端口转发的 UDP 扩展。
2. **生态覆盖**：探索 iPad / iOS 控制端适配（Safari WebCodecs 专项优化或基于 `gomobile` 复用核心层）。

## 8. 专题文档索引

| 文档 | 内容 |
| --- | --- |
| [工程规范与发布契约](docs/engineering-standards.md) | 工程评审、预览验收、正式版公开及审批门禁 |
| [设备更新管理](docs/update-channel-policy.md) | 渠道策略、静态清单与持久化远程安装任务 |
| [用户偏好与规则同步](docs/user-preferences-sync.md) | 账号级偏好、设备星标、端口转发规则模板与移动端按键方案云同步 |
| [P2P 与传输层演进](docs/p2p-transport-architecture.md) | 传输架构、通道选择和演进方案 |
| [虚拟显示器](docs/virtual-display.md) | 虚拟屏的配置、使用和排查 |
| [本地端口转发](docs/port-forward.md) | 桌面端本地 TCP 端口转发页面、权限模型、三链路承载与生命周期契约 |
| [新手指引与安装包体验](docs/onboarding.md) | 全 5 端首次初始化、使用指引与环境体检、浅色极简安装包及统一更新体验 |
| [串流恢复](docs/stream-recovery.md) | 弱网、断流和恢复场景对照测试 |
| [跨端功能矩阵](docs/feature-matrix.md) | 各端能力、交互入口和快捷键 |
| [中英文界面](docs/i18n.md) | 各端语言资源与维护规则 |
| [串流控件动效](docs/motion.md) | 跨端动效令牌与同步方式 |

文件传输、远程终端、WOL 唤醒、审计日志和会话管理继续由本总纲和跨端功能矩阵说明。较大重构、跨端协议变更或新增复杂状态流转时，再为对应业务建立专题并补入索引。
