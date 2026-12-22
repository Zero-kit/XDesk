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
  - **账号、设备与审计中心**：JWT 鉴权、用户注册/管理、设备归属校验、在线心跳、硬件元数据同步、预览图缓存与操作审计日志。
  - **信令网关**：转发 `rtc.offer` / `rtc.answer` / `rtc.ice` / `quic.offer` / `quic.answer` / `relay.request` 及设备远程指令。
  - **内置 STUN/TURN 与 `/ws/relay` 中继**：默认与 HTTP 共用同端口（TCP+UDP `:8080`，TURN 转发 UDP `49152-49252`）；内置 `pion/turn` 支持 Peer IP 过滤；仅 TCP 可达网络（如单端口 `frp`）下自动降级为 `/ws/relay`（优先级队列 + 心跳保活）。
  - **内嵌 Web 控制端**：通过 Go `embed` 打包共享前端静态产物，单二进制即可提供完整 Web 控制台与串流入口。
- **`XDesk` 统一桌面端（Tauri v2 Rust + Go sidecar）**
  - **Rust 外壳 (`client/src-tauri`)**：单实例管理、系统托盘、自更新、macOS 权限与签名、Windows 服务与虚拟显示器驱动（VDD）安装、窗口作用域的本地文件授权、本地回环 IPC。
  - **被控端 sidecar (`xdesk-host`)**：采屏、硬编（macOS ScreenCaptureKit + VideoToolbox；Windows DXGI / `gfxcapture` + AMF/NVENC/QSV/MFT；Linux X11/Wayland PipeWire + FFmpeg）、4 信号光标状态检测、输入注入、双向剪贴板、文件管理与远程终端。
  - **原生控制端 sidecar (`xdesk-viewer`)**：macOS Cocoa + VideoToolbox、Windows Win32 + D3D11 + MediaFoundation、Linux SDL2 + FFmpeg（VA-API/NVDEC/软解），支持独立多屏窗口与工具窗口。
- **`XDesk` Android 端（Kotlin + Jetpack Compose + `gomobile`）**
  - 通过 `server/pkg/mobilecore` 打包为 `xdeskcore.aar`（`arm64` + `amd64`）。
  - 控制端支持触控板/直触、虚拟按键、手柄、画质/多屏切换与仅观看模式；被控端支持 MediaProjection 屏幕共享（仅观看模式）。

---

## 3. 传输与协议设计

采用 **「QUIC 直连 → WebRTC（P2P/TURN）→ `/ws/relay` 单端口中转」** 三级传输链路（后续多通道无感升级架构见 [docs/p2p-transport-architecture.md](docs/p2p-transport-architecture.md)）：

### 3.1 控制面信令（WebSocket over TLS）
- `device.register` / `device.heartbeat`：设备注册、在线状态、显示器列表与编码能力上报。
- `quic.offer` / `quic.answer`：原生客户端/Android 局域网与公网双栈 QUIC 直连（ALPN `xdesk-quic-v1`）。
- `rtc.offer` / `rtc.answer` / `rtc.ice`：WebRTC P2P / TURN 会话协商。
- `relay.request`：单端口 TCP `/ws/relay` 兜底中转（支持桌面串流、`workspace`、`files`、`terminal` 模式）。

### 3.2 媒体通道
- **视频**：优先 H.265 / AV1，H.264 兜底；禁用 B 帧、按需支持 4:4:4 清晰文字模式与自适应码率（ABR）。
- **音频**：Opus 实时传输（Windows WASAPI、macOS CoreAudio、Linux PulseAudio/SDL2、Web AudioWorklet）。

### 3.3 双路数据通道（WebRTC DataChannel / QUIC Streams / WS Relay）
| 通道 | 可靠性 | 用途 |
| :--- | :--- | :--- |
| `input-rt` | 非有序、不可靠 | 鼠标相对位移 $(\Delta x, \Delta y)$、滚轮、手柄高频状态（紧凑二进制帧） |
| `ctrl-reliable` | 有序、可靠 | 键盘 Down/Up、绝对坐标点击、剪贴板、智能鼠标状态、显示器切换、`Ctrl+Alt+Del`、文件/终端协议 |

---

## 4. 「智能鼠标」设计

1. **被控端 4 信号检测（Windows）**：`GetCursorInfo()` 显隐检测（主信号）、`GetClipCursor()` 裁剪区域检测（辅助）、中心复位检测（兜底 1）、透明光标 Alpha 检测（兜底 2）。
2. **非对称防抖**：自由态 → 锁定态 0ms 立即生效；锁定态 → 自由态 30~50ms 防抖并附带远端坐标 `(x, y)`。
3. **控制端响应**：
   - 桌面原生端：启用 Raw Input（`WM_INPUT` / macOS `CGEvent` delta）、2~4ms 高回报率微聚合、退出锁定时自动对齐远端光标。
   - Web 端：通过 `requestPointerLock({ unadjustedMovement: true })` + `Keyboard Lock API` 适配浏览器沙盒。
4. **仅观看模式（View-Only）**：支持从设备卡下拉菜单或会话内快捷键切换，进入时自动释放已按住的键鼠/手柄状态，屏蔽所有输入与剪贴板发送，保留多屏切换与观察能力。Web 串流默认保留本机指针，用户可在观看设置里选择远端光标。

---

## 5. 页面与功能规划

### 5.1 核心产品原则
- **界面语言** 默认跟随系统，可在登录页和主界面选择简体中文或英语，详见 [docs/i18n.md](docs/i18n.md)。
- **同账号免确认直连**：同一账号名下设备默认互信，通过「本机被控」单向总开关控制是否允许被反控。
- **零配置登录页**：默认连接当前站点（Web）或内置服务地址（桌面/Android），支持随时修改并测活。

### 5.2 页面与模块职责
| 模块 | 适用端 | 核心职责 |
| :--- | :--- | :--- |
| **我的设备 (`DevicesPage` / `DevicesScreen`)** | Web + 桌面 + Android | 设备卡片、在线筛选、星标收藏、分组/备注、预览图刷新、**控制模式 / 仅观看**连接、WOL 唤醒、远程重启/关机/更新、快捷打开工具窗口 |
| **独立工具窗口 (`workspace` / `files` / `terminal`)** | Web + 桌面 | 多屏与远程应用启动台、双栏文件管理（断点续传/校验）、多标签远程终端（xterm） |
| **串流悬浮 HUD (`StreamHudBar` / 原生栏 / `StreamHudOverlay`)** | Web + 桌面 + Android | 实时性能胶囊、仅观看切换、画质/帧率/4:4:4、智能鼠标/光标模式、多屏与虚拟屏管理、声音/剪贴板、快捷组合键、隐私黑屏、断线重连 |
| **串流与输入 (`StreamInputPage`)** | Web + 桌面 | 默认画质/帧率/编码、鼠标模式、声音与剪贴板同步偏好 |
| **本机被控 (`LocalHostPage`)** | 仅桌面端 | 允许反控总开关、开机自启服务、macOS 权限与签名、Windows 虚拟屏（VDD）驱动、硬件编码器与共享配置 |
| **操作日志 (`AuditLogsPage` / `AuditScreen`)** | Web + 桌面 + Android | 登录会话、远程连接/断开、工具调用（文件/终端）、远控指令审计追踪 |
| **账号与安全 (`AccountPage` / `AccountScreen`)** | Web + 桌面 + Android | 修改密码、会话踢下线、客户端更新检测、管理员服务端全局配置（开放注册 / STUN/TURN） |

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
- **Android 端**：Kotlin + Jetpack Compose Material3 + OkHttp + Coroutines + `gomobile`（`xdeskcore.aar`）。

### 6.3 实际仓库结构

```text
XDesk/
├── DESIGN.md                     # 架构与设计文档（本文件）
├── README.md                     # 快速部署、本地构建与运维指南
├── docker-compose.yml            # xdesk-server 单容器编排（含 STUN/TURN 端口）
├── .dockerignore                 # Docker 构建上下文过滤
├── config/                       # 单一数据源（release.json / stream.json / icons.sha256）
├── design/                       # 共享动效令牌（motion.json）
├── docs/                         # 专题文档（P2P 架构、功能矩阵、i18n、虚拟屏、断流恢复）
├── scripts/                      # 版本同步、图标校验、本地构建与 Release Notes 生成
├── server/                       # Go 后端、Agent、原生 Viewer 与 gomobile 核心
│   ├── Dockerfile                # 多阶段无宿主机污染构建
│   ├── cmd/
│   │   ├── xdesk-server/         # 主服务（embed Web + API + 信令 + 内置 TURN + WS 中继）
│   │   ├── xdesk-host/           # 被控端 sidecar
│   │   ├── xdesk-viewer/         # 原生硬解控制端 sidecar
│   │   └── xdesk-gpu-check/      # 硬件编码能力探测工具
│   ├── internal/                 # auth / displayprotocol / hostagent / iceconfig / messages /
│   │                             # product / qstream / relay / signaling / store / stream / viewer / webui
│   └── pkg/mobilecore/           # gomobile 封装（供 Android 复用）
├── web/                          # 共享前端（同时供 Server 内嵌与 Tauri 打包）
│   └── src/
│       ├── components/           # AppShell / CommandPalette / devices / stream / host / account / ui.tsx
│       ├── hooks/                # 串流、输入、音频、菜单定位、无头会话 Hooks
│       ├── i18n/                 # 中英双语目录
│       ├── lib/                  # API、传输、更新器、文件传输、产品常量
│       └── pages/                # 登录、设备、串流、工具窗口、本机被控、审计日志、账号
├── client/src-tauri/             # Tauri v2 统一桌面端外壳
│   └── src/                      # config / host_manager / local_files / local_ipc / macos_permissions /
│                                 # system_ops / tool_window / tray / updater / viewer_window / virtual_display
├── mobile/android/               # Android 原生客户端（Jetpack Compose）
└── .github/workflows/            # CI、三端桌面安装包、服务端二进制/Docker、Android APK 工作流
```

---

## 7. 演进路线图

1. **工程与发布基线加固**：完善 `.dockerignore` / Dockerfile 缓存、CI 全端缓存与前端产物复用、更新器校验与预发布版本号比较、SQLite 迁移版本化。
2. **shadcn/ui 与跨端视觉统一**：Web 引入 Radix Primitives 与标准 CSS 变量 Token，统一串流 HUD 深色毛玻璃、终端标签栏与 Android/原生查看器样式及主题同步。
3. **底层脆弱轮子替换**：Rust 引入 `sha2` / `getrandom` / 标准 HTTP 客户端替换子进程拼接；Android 引入 `kotlinx.serialization` 替换手写 JSON 解析。
4. **传输层与架构解耦**：按 [docs/p2p-transport-architecture.md](docs/p2p-transport-architecture.md) 拆分 `DesktopSession` 与 `TransportManager`，实现多通道并存与无感直连升级；合并 `mobilecore` 与 `hostagent` 公共传输层；拆分 `StreamHudBar`、`StreamHudOverlay`、`signaling/hub.go` 等大模块。

---

## 8. 工程评审与质量红线

本节用于 PR 审查、发版前复盘与 AI 全量巡检。所有检查项均应给出明确结论，不得以「能跑就行」跳过。

### 8.1 用户体验与 shadcn/ui 视觉红线
- **组件与令牌一致性**：
  - Web 端基础交互原语统一使用 `web/src/components/ui.tsx`（基于 Radix Primitives + `cva` + 标准 CSS 语义变量 `--background` / `--foreground` / `--card` / `--muted` / `--border` / `--ring` / `--destructive`）。
  - **禁止**在业务页面直接裸写原生 `<select>`、`<input type="checkbox">` 或绕开语义变量随意堆砌 `zinc-*` / `amber-*` / `red-*` 硬编码色值。
  - **禁止**重复手写分段切换栏（统一复用 `SegmentedControl`）。
- **浮层与主题连贯性（感知不割裂）**：
  - 所有下拉菜单、弹窗、确认框必须使用 Portal 渲染与视口避让定位（如 `useMenuPlacement`），**禁止**在卡片内部使用未避让的 `absolute top-full` 导致底部裁切或遮挡。
  - 菜单项图标与文本对齐风格、图标尺寸（`w-3.5 h-3.5` / `size-3.5`）保持全站一致。
  - 全屏串流 HUD 展开态与折叠态**统一保持深色半透明毛玻璃浮层**（使用 `hud-surface` / `hud-border` / `hud-text` / `hud-muted`），避免浅色模式下在深色远程画面上方出现刺眼实色白条。
  - 工具窗口（如终端顶部标签栏）必须跟随主窗口明暗主题，**禁止**浅色标题栏紧贴硬编码深色标签栏造成上下断层。
- **跨端视觉、语言与快捷键对齐**：
  - Android Compose（`Theme.kt` / `ZincComponents.kt`）与 Windows/macOS 原生查看器对齐同一套 Zinc 色板、单色 Switch（禁绿色选中态）、柔红底红字危险按钮（禁实心大红按钮）与圆角层级。
  - 中英文切换逻辑全端统一（如 macOS 原生端必须匹配 `en*` 前缀而非严格等于 `"en-US"`），严禁出现半中半英混显；状态文案语义必须准确（如连通性检测中显示「检测中」而非「测速」）。
  - 核心快捷键（全屏、性能浮层、仅观看、工具窗口）在各端保持一致并在 `docs/feature-matrix.md` 中有据可查。
- **易用性与错误反馈**：
  - **禁止**在重命名、备注、删除、踢出会话、修改服务端设置等用户操作中写空 `catch` 静默吞错；失败必须通过 Toast 或内联状态提示给出可理解的报错。
  - 成功态与失败态颜色严格区分（错误用 `error-text` / `hud-danger` + `role="alert"`，**禁止**把失败文案渲染为绿色）。
  - 列表与表单兼顾加载态、空态、错误态、窄屏/触控热区、双向横竖屏安全区与无权限引导（macOS 录屏/辅助功能、Android 未知来源安装）。

### 8.2 开发架构、解耦与轮子复用红线
- **禁止因过度极简依赖而手造脆弱轮子**：
  - 仅在核心业务与低延迟媒体链路按需自研。
  - 对于 **HTTP/TLS/代理探测、加密哈希（SHA-256）、OS CSPRNG 随机数、JSON 序列化、UI 无障碍交互原语（Select / Checkbox / Switch / Dialog）** 等基础设施，**必须**选用成熟轻量的标准库或官方原语（例如 Web 的 Radix Primitives / `clsx` / `cva`，Rust 的 `ureq` / `sha2` / `getrandom`，Android 的 `kotlinx.serialization`）。
  - **严禁**通过调用外部命令行（`curl` / `shasum` / `sha256sum` / `certutil`）、正则/子串抓取 GitHub HTML 页面、手写 HTTP/1.1 报文解析或弱随机回退（时间戳 + PID + `RandomState`）来替代标准库。
- **模块化与反耦合**：
  - 避免单文件混杂多职责（如信令路由、预览图缓存、审计生命周期应拆文件分治）；超大组件与高频 Props/参数膨胀（如 HUD 工具栏）应按职责拆分或分组传参。
  - 跨端共用规则（代理 Fake-IP 过滤、协议常量、画质/显示预设、版本号、图标）必须收敛到单一数据源，**禁止**在多个包/平台之间复制粘贴同一套实现。
- **版本、图标与协议统一**：
  - 版本号与图标严格以 `config/release.json`、`client/src-tauri/icons/icon.png` 为单一数据源，通过 `scripts/sync-config.py` 与 `scripts/sync-icons.sh` 同步（包括 `windows.manifest` 等容易遗漏的清单）并由 CI 强校验。
  - 核心信令与数据协议必须携带显式 `protocol_version`，避免多端灰度联调时出现静默协议错配。
- **无历史兼容包袱（对照第 1 节核心原则）**：
  - 每次评审顺手检查并清理废弃兼容分支、旧版迁移循环（如重复忽略 `duplicate column` 的 `ALTER TABLE`）、失效标识文件回退（如旧 `XDesk-build-*`）以及过时的架构文档描述。

### 8.3 安全、性能与长连接稳定性红线
- **安全与隐私边界**：
  - 本地 IPC 必须使用 OS CSPRNG 生成鉴权 Token 并绑定回环地址；本地文件授权严格限定窗口与目录作用域，防止路径穿越与符号链接逃逸。
  - 客户端自更新强制校验下载源为官方 GitHub Release HTTPS 白名单，校验证书、最小体积、非 HTML 文件头、可执行文件魔数与 SHA-256 摘要，校验失败必须删除临时文件并终止安装。
  - **严禁**将 Token、代理凭据、终端输入输出、剪贴板正文或用户敏感错误栈写入审计日志或普通日志文件。
  - 公网部署场景关注 `XDESK_TURN_DENY_PRIVATE` 防 SSRF 过滤。
- **低延迟与弱网恢复**：
  - 建连关键路径禁止同步阻塞慢接口或串行网络探测：ICE 配置使用长 TTL + 后台异步续期；STUN 探测必须并发执行并共享总超时预算（且确保 `defer` 复位读截止时间）。
  - 全传输路径（QUIC 与所有 Pion/Web 端 WebRTC）必须过滤代理 Fake-IP（`198.18.0.0/15`）并保留 VPN/CGNAT（`100.64.0.0/10`）与 IPv6；WebRTC 显式开启 `max-bundle` 与 `rtcpMuxPolicy: require`。
- **资源释放与有界日志**：
  - 关窗、断线、切屏、取消传输、进入仅观看模式时，必须释放按住的键鼠/手柄状态、定时器、事件监听、Goroutine、文件句柄与过期连接，杜绝泄漏与卡键。
  - 客户端/更新器本地日志必须有体积上限与截断/轮转策略（如 `xdesk-update.log` 上限 512 KiB），防止长期运行无限膨胀。

### 8.4 运维、升级与构建产物红线
- **容器隔离与洁净构建**：
  - 维护根目录 `.dockerignore`，排除 `.git`、`client/`、`mobile/`、`bin/`、`data/`、`web/node_modules/` 与本地编译二进制，避免 Docker 上下文膨胀至 GB 级。
  - 多阶段 Dockerfile 必须显式拷贝前端源码与配置，**严禁** `COPY web ./web` 让宿主机 `node_modules` 覆盖容器依赖，并启用 BuildKit 缓存挂载。
  - `.gitignore` 完整覆盖全端临时/构建产物；前端构建（`emptyOutDir: true`）不得删除已追踪的 `server/internal/webui/dist/.gitkeep`，确保构建后 `git status` 干净。
  - 定期清理本地过期测试包与临时归档，严禁将二进制、`.db`、`.log`、`.DS_Store`、`.apk` 提交进 Git。
- **CI/CD 效率**：
  - Go / npm / Rust（`Swatinem/rust-cache@v2`）/ Gradle（`org.gradle.caching=true` & `parallel=true`）缓存必须配齐。
  - 共享 Web 前端产物在多平台矩阵中只构建一次并上传复用，避免多 OS 重复安装与编译。
- **升级可靠性**：
  - SemVer 版本比较必须正确处理预发布后缀（如 `1.2.3-rc.1 < 1.2.3-rc.2 < 1.2.3`）。
  - Android 更新器必须流式校验 APK SHA-256、检查 `canRequestPackageInstalls()` 未知来源权限，并在构建中（`isBuilding`）给出准确提示而非误报「已是最新」。
  - Windows 静默升级与 NSIS 钩子必须按安装目录路径精准结束自身 `ffmpeg.exe`，**严禁**全局 `taskkill /F /IM ffmpeg.exe` 误杀用户其他进程。
  - SQLite 表结构变更必须使用事务包裹并维护 `PRAGMA user_version`。
  - 部署与 Release Notes 文档必须包含完整端口（含 TURN UDP 端口段 `49152-49252`）及 SQLite WAL 安全备份命令。
- **发布流水线契约（与更新器强耦合，改动前必须核对）**：
  - **双分支流转**：仓库仅保留 `dev` 和 `main` 两条常驻分支。日常改动进 `dev`，按主题拆分提交，由 GitHub CI 验证。`main` 每个正式版本只保留一笔以当前 `main` 为基线的压缩发布提交（如 `发布 v0.6.2`）。推进 `main` 后，正常将 `main` 合并回 `dev` 并显式处理版本配置冲突。正式发布后保留原标签和附件，修复发新版本。
  - **标签触发统一发布**：发预览版时为选定的 `dev` 提交推送与 `config/release.json` 一致的标签，例如 `v0.6.2-dev.1`。正式标签打在压缩发布提交上，例如 `v0.6.2`。`release.yml` 先校验配置并创建唯一 GitHub Release 草稿，再并行构建服务端二进制、桌面安装包、Android 签名 APK 和多架构 Docker 镜像。各端安装包、二进制和校验文件上传到同一草稿。Docker 构建阶段推送固定版本与提交标签。
  - **公开后推进 Docker 浮动标签**：全端构建通过且资产齐全后，`finalize` 自动公开 GitHub 预发布版，再调用共用工作流推进 `:dev`。正式版的草稿由维护者验收并公开，公开事件触发同一工作流推进 `:latest`。推进前验证 Release 已公开、资产齐全，并核对同渠道中已公开版本的 SemVer 顺序。自动推进与手动重试按渠道串行，较旧候选跳过。
  - **双渠道更新策略（`stable` / `preview`）**：桌面端与 Android 均支持切换稳定版 / 预览版更新渠道。稳定版仅跟踪 GitHub 正式发布（`/releases/latest`），预览版查询 `/releases` 并按 SemVer 顺序接收更新的预发布版本；Android 构建号在预览版和正式版之间统一递增以保证覆盖安装（并校验已发布构建号）。
  - **Tag 强一致门禁与 Windows 安装验收**：推送 `v*` 标签由 `release.yml` 统一触发服务端、桌面三端与 Android 工作流，均以 `sync-config.py --check --tag` 校验标签与 `config/release.json` 一致。`sync-config.py` 为 Tauri MSI 生成 WiX 要求的数字版本。Windows runner 校验 NSIS `.exe` 与 MSI `.msi` 均成功产出，真机分别验证首轮 `dev.1 → dev.2 → 正式版` 的覆盖安装。Windows Installer 比较产品版本时只使用前三段。
  - **桌面端先传安装包、后传 `SHA256SUMS-{target}.txt`**：`web/src/lib/desktopBuild.ts` 与 Rust `updater.rs` 依赖校验文件内的 `# XDesk build: <run_id>-<run_attempt>` 及 `updated_at >= 安装包上传时间` 判定同版本重建就绪，上传顺序不可颠倒。
  - **Android 正式发版强制 Release 签名 + 摘要标记**：`v*` 标签缺少 `ANDROID_KEYSTORE_BASE64` 必须直接失败（仅 `workflow_dispatch` 允许回退 Debug 签名）；附带的 `XDesk-android-build-{code}-{sha256}.txt` 同时承担同版本覆盖更新与 SHA-256 兜底校验。
  - **前端单次构建跨平台复用**：`build-client.yml` 由 `build-web` 统一产出前端静态产物并注入同一 `XDESK_BUILD_ID`，再分发给 Windows / macOS / Linux 矩阵，确保三端产物与构建号一致。

### 8.5 提交规范与发布前统一门禁命令
- 提交说明与 Release 内容使用中文（Release 内容参考历史版本），生成的构建目录排除在提交之外。
- 提交前按主题拆分为原子 commit（避免把无关功能、CI 改动、文档与修复混在同一提交）。
- 涉及多端或核心链路改动后，按以下顺序执行统一门禁校验（所有命令应 0 报错；新增/修改测试不得误删已有断言）：

```bash
# 1. 单一数据源、图标、多端翻译与动效令牌校验
python3 scripts/sync-config.py --check && \
python3 scripts/test-sync-config.py && \
bash scripts/sync-icons.sh --check && \
python3 scripts/check-i18n.py && \
python3 scripts/sync-motion.py --check

# 2. Go 服务端 / Agent / Viewer / MobileCore 静态检查、竞态测试与交叉编译
(cd server && go vet ./... && go test -race -timeout=90s ./... && \
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /dev/null ./cmd/xdesk-server && \
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/xdesk-host && \
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/xdesk-viewer && \
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /dev/null ./cmd/xdesk-host)

# 3. Web 前端类型检查、单测与生产构建（完成后确认 .gitkeep 未被污染）
(cd web && npm run typecheck && npm test && npm run build) && \
git status --short server/internal/webui/dist/.gitkeep

# 4. Tauri Rust 静态检查与单元测试
(cd client/src-tauri && cargo check --tests && cargo test --lib)
```
