# XDesk 架构与设计文档

> **XDesk** 是一款面向多端多系统的开源自建低延迟远程桌面与游戏串流系统，提供「零配置账户同步」与「FPS 智能鼠标」体验。

---

## 1. 项目概述与核心目标

1. **完全开源可自建**：不依赖第三方商业账号或中继服务，所有信令、设备状态、TURN 中继均由用户自行掌控。
2. **零配置、只登账号**：编译客户端安装包时内置自建域名；安装打开后无需填写 IP、Key 或配对码，登录账号即可自动注册本机并同步名下所有设备，点击即连。
3. **服务端 + Web 控制端同服务**：Go 服务端通过 `embed` 内嵌 Web 控制端静态资源，单二进制 / 单容器即可同时提供 API、信令与浏览器免安装远控入口。
4. **控制端 + 被控端同安装包**：基于 Tauri v2 的统一桌面客户端，安装后同时承担「控制端（前台 UI + WebRTC 渲染 + 原生输入捕获）」与「被控端（后台常驻采集、编码与输入注入）」双重角色。
5. **多端多系统覆盖**：Web 端跨平台即开即用；桌面端覆盖 Windows / macOS / Linux。
6. **FPS 智能鼠标**：被控端实时感知光标显隐与锁定状态，自动通知控制端在「相对鼠标（3D 视角）」与「绝对鼠标（桌面/背包菜单）」间毫秒级切换，配合高回报率微聚合与退出光标对齐，告别手动快捷键切换。

---

## 2. 总体系统架构

整个项目收敛为 **2 个核心交付物**（`xdesk-server` 内置 STUN/TURN 与 WebSocket 中继，不再强制依赖外部 `coturn`）：

```mermaid
flowchart LR
    subgraph Server["产物 1：xdesk-server（Go 单二进制 + 内嵌 Web 控制端）"]
        API["HTTP API（账号 / 设备列表 / 鉴权）"]
        WS["WebSocket 信令（心跳 / SDP / ICE / QUIC 协商）"]
        TURN["内置 pion/turn（同端口 STUN / TURN 中继）"]
        WSR["/ws/relay（单端口 TCP 兜底中继）"]
        WEB["embed 静态资源（Web 控制端）"]
        DB[("SQLite（modernc.org/sqlite）")]
        API --- DB
        WS --- API
    end

    subgraph Client["产物 2：XDesk 统一桌面端（Tauri v2 + Go sidecar）"]
        UI["共享前端 UI（React + TS + Tailwind + WebCodecs）"]
        HOST["xdesk-host 侧边车（ScreenCaptureKit / DXGI+FFmpeg / 双向剪贴板）"]
        VIEWER["xdesk-viewer 侧边车（可选原生硬解窗口）"]
        UI --- HOST
        UI --- VIEWER
    end

    Browser["任意浏览器（Web 控制端）"]

    Browser -- "HTTPS / WSS" --> Server
    Client -- "HTTPS / WSS" --> Server
    Browser <-- "WebRTC（P2P / TURN）或 /ws/relay" --> Client
    Client <-- "qstream QUIC / WebRTC / /ws/relay" --> Client
```

### 交付物职责拆解

- **`xdesk-server`（Go 单二进制 / Docker）**
  - **账号与设备注册中心**：JWT 鉴权、用户账号管理、设备归属校验、在线状态心跳与硬件元数据同步。
  - **WebRTC / QUIC 信令网关**：转发双方 `rtc.offer` / `rtc.answer` / `rtc.ice` / `quic.offer` / `relay.request`。
  - **内置 STUN/TURN 与 `/ws/relay` 中继**：默认与 HTTP 共用同端口（TCP+UDP `:8080`），内置 `pion/turn` 支持 Peer IP 过滤；在仅 TCP 可达网络（如单端口 `frp`）下自动降级为 `/ws/relay`（带独立写协程、有界队列与心跳超时）。
  - **内嵌 Web 控制端**：通过 Go `embed` 打包共享前端静态产物，单二进制即可提供完整 Web 控制台与串流入口。
- **`XDesk` 统一桌面端（Tauri v2 + Go sidecar）**
  - **控制端模式**：复用与 Web 端相同的 React 前端（支持 WebRTC 与 WebCodecs `/ws/relay`），并支持启动原生硬解侧边车 `xdesk-viewer`（JWT 通过环境变量 `XDESK_TOKEN` 传递）。
  - **被控端模式**：通过 Tauri 管理的 Go 侧边车 `xdesk-host` 负责采屏、硬编（macOS ScreenCaptureKit + VideoToolbox；Windows FFmpeg `ddagrab` + AMF/NVENC/QSV 零拷贝管线，MFT 兜底）、光标状态检测、输入注入与双向文本剪贴板同步。

---

## 3. 传输与协议设计

为同时满足 **浏览器 Web 控制端免安装** 与 **超低延迟抗丢包**，XDesk 采用 **WebSocket 信令 + 标准 WebRTC 媒体与数据通道**：

### 3.1 控制面信令（WebSocket over TLS）
- `auth.login` / `device.register`：账号登录、生成或校验本地设备唯一 ID，上报设备能力。
- `device.heartbeat`：周期上报在线状态、当前显示器分辨率/刷新率与可用硬编器（NVENC/AMF/QSV/VideoToolbox）。
- `rtc.offer` / `rtc.answer` / `rtc.ice`：点对点会话建立与动态码率/编码器协商。

### 3.2 媒体通道（WebRTC RTP over UDP/SRTP）
- **VideoTrack（优先 H.265 / AV1，H.264 兜底）**：
  - **零拷贝采集**：Windows 使用 DXGI Desktop Duplication API，macOS 使用 ScreenCaptureKit，Linux 适配 PipeWire/DRM，显存直通编码器，避免 CPU 内存拷贝。
  - **极速低延迟参数**：彻底禁用 B 帧（仅 I/P 帧），关闭编码缓冲队列，启用 **Intra-Refresh（帧内刷新）** 打散关键帧流量尖峰。
  - **动态帧率（VFR）与脏区域跳过**：静止画面接近零码率，画面变动瞬间拉满目标帧率（60 / 120 / 144 FPS）。
  - **弱网抗性**：依托 WebRTC 原生 NACK / FEC（前向纠错）与 GCC 拥塞控制，优先保证帧率与操控跟手度。
- **AudioTrack（Opus）**：低延迟系统音频捕获（Windows WASAPI Loopback），20ms 帧长实时传输。

### 3.3 双路 DataChannel（键鼠与状态同步）
| 通道名称 | 可靠性配置 | 用途 | 设计原因 |
| :--- | :--- | :--- | :--- |
| `input-rt` | `ordered: false, maxRetransmits: 0` | 鼠标相对位移 $(\Delta x, \Delta y)$、滚轮 | 绝对禁止队头阻塞，丢包即抛弃，永远只响应最新位置 |
| `ctrl-reliable` | `ordered: true`（可靠有序） | 键盘 Down/Up、绝对坐标点击、剪贴板、**智能鼠标状态指令**、`Ctrl+Alt+Del` | 确保按键不粘连、状态切换与文本同步 100% 准确 |

---

## 4. 「智能鼠标」设计

智能鼠标的核心在于**被控端实时识别前景应用是否处于 3D 视角锁定态**，并驱动控制端自动切换捕获方式，同时保证切换瞬间的手感连贯。

### 4.1 被控端 4 信号光标状态检测（Windows）

被控端轮询（或结合 WinEvent Hook 事件驱动，周期 16~20ms）采集以下 4 个信号综合判定：

1. **光标显隐检测（主信号）**：调用 `GetCursorInfo()` 检查 `CURSORINFO.flags & CURSOR_SHOWING`。绝大多数 FPS 进入 3D 视角时会隐藏系统指针。
2. **裁剪区域检测（辅助信号）**：调用 `GetClipCursor()` 检查光标活动矩形是否被游戏限制在极小区域（如窗口中心 1×1 或 ≤4×4 像素）或强锁定在游戏客户区内。
3. **中心复位检测（兜底 1）**：针对不隐藏光标、每帧强行调用 `SetCursorPos()` 拉回屏幕中心的老游戏——若短时间内检测到注入位移后光标瞬间弹回窗口中心，判定为锁定态。
4. **透明光标检测（兜底 2）**：针对替换全透明自定义光标的特殊游戏——采样当前 `HCURSOR` 位图 Alpha 通道，全透明则视为隐藏态。

### 4.2 非对称防抖策略
- **自由态 → 锁定态（0ms 立即生效）**：一旦命中锁定条件，立刻发送 `CURSOR_LOCKED` 状态包，确保开镜、切回游戏视角零延迟响应。
- **锁定态 → 自由态（30~50ms 防抖）**：避免某些游戏切换武器/切界面时闪烁 1~2 帧光标导致误解锁；确认持续可见后发送 `CURSOR_FREE(x, y)`，附带当前远端光标坐标。

### 4.3 控制端切换与手感优化
- **桌面客户端（Tauri 原生层）**：
  - 收到 `CURSOR_LOCKED`：立即隐藏本地光标、锁定指针并启用 **Raw Input**（`WM_INPUT` / macOS `CGEvent` delta），完全绕过系统加速曲线。
  - 收到 `CURSOR_FREE(x, y)`：立即解锁指针，**并将本地光标自动对齐到远端 `(x, y)` 映射位置**，消除按 `Tab`/`Esc` 开背包时的光标瞬移感。
  - **高回报率微聚合**：针对 1000Hz~8000Hz 游戏鼠标，在客户端做 **2~4ms 微窗口累加**（仅合并连续移动的 $\Delta x, \Delta y$，点击事件立即冲洗发送），防止高频小包打满链路。
- **Web 控制端（浏览器安全沙盒适配）**：
  - 由于浏览器不允许服务端静默调用 `requestPointerLock()`，全屏点击进入串流后通过 `requestPointerLock({ unadjustedMovement: true })` + `Keyboard Lock API` 保持全程锁定。
  - 游戏内隐藏光标时透传 $\Delta x, \Delta y$；游戏内切出菜单显示光标时，浏览器无需退出锁定，由被控端或控制端把增量映射到远端指针移动，实现「全程不切模式」的近似体验；长按 `Esc` 才退出本地锁定。

### 4.4 被控端输入注入分级
1. **默认层（`SendInput`）**：零驱动门槛，满足日常办公、单机 FPS 与绝大多数网游。
2. **驱动扩展层（预留虚拟 HID 接口）**：抽象 `InputInjector` trait，支持接入带签名的虚拟 HID 鼠标驱动，消除 `LLMHF_INJECTED` 注入标记。
3. **硬件 HID 旁路（终极反作弊兜底）**：支持通过串口/UDP 转发 $(\Delta x, \Delta y)$ 至外接 **ESP32-S3 / RP2040** 物理 USB 鼠标模拟器，绕过强内核反作弊检测。

---

## 5. 页面与功能规划（角色边界、桌面/Web 差异与剪贴板同步）

### 5.1 核心产品原则
- **界面语言** 默认跟随系统，可在登录页和主界面顶栏的主题按钮旁选择简体中文或英语。界面状态使用稳定标识，显示时再翻译。详见[国际化维护说明](docs/i18n.md)。
- **同账号免确认直连**：同一账号名下设备默认完全信任，无需二次弹窗确认即可建立远程连接与剪贴板同步；通过「本机被控」里的单向隔离总开关解决“临时不希望本机被反控”的场景。
- **零配置登录页**：桌面端与 Web 端登录页均只展示内置自建域名与在线延迟、账号与密码输入框，不堆砌多余复选框——桌面端登录后默认将本机注册为可被控设备；Web 端定位为纯控制端，永远不注册本机。

### 5.2 四区域严格控制边界

| 所属区域 | 适用端 | 核心职责 | 包含的按钮 / 开关范围 |
| :--- | :--- | :--- | :--- |
| **顶栏 & 侧边栏** | Web + 桌面 | 仅承担全局导航，不放业务开关或鼠标状态徽章 | 侧栏：`我的设备` / `串流与输入` / `本机被控`（仅桌面）/ `账号与安全`<br>顶栏：快速搜索设备 `⌘K`、界面语言、主题切换（跟随系统 / 浅色 / 深色） |
| **串流与输入**（控制端偏好） | Web + 桌面 | 决定**我连别人时**的默认画面与鼠标手感 | • **画质默认**：画质预设（省流/均衡/原画）、帧率上限（60/120/144）、编码偏好（自动/AV1/H.265/H.264）、色度采样（4:2:0 / 4:4:4）<br>• **鼠标模式**：桌面端为「智能鼠标（自动 / 强制相对 / 强制绝对）」；Web 端为「浏览器指针锁定偏好（Pointer Lock）」<br>• *(仅桌面端)* 原生 Raw Input、高回报率微聚合（2~4ms）、退出锁定自动对齐光标<br>• **声音与协作**：默认开启声音、双向剪贴板同步（默认文本+图片 / 仅文本 / 关闭） |
| **串流悬浮 HUD**（当前会话） | Web + 桌面 | **当前会话期间**的实时覆盖控制 | • 监控胶囊（可隐藏）：`RTT · FPS · 码率 · 编码 · 鼠标当前模式`<br>• 实时切换：智能鼠标/指针锁定模式、画质预设、帧率、多屏切换（屏1/屏2/虚拟屏）<br>• 即时动作：`Ctrl+Alt+Del` / `Win`、声音开关、剪贴板快捷开关（Web 端额外提供一键同步按钮）、全屏、断开 |
| **本机被控**（被控端权限） | **仅桌面端** | 决定**别人连我这台机时**的运行与硬件策略 | • **安全与无人值守**：允许同账号控制本设备（单向远控总开关，默认开）、开机自启守护服务（锁屏/UAC 就绪状态）、断开连接后自动锁屏<br>• **显示与隐私**：无显示器时自动启用虚拟屏、被控时开启隐私屏与本地静音<br>• **底层硬件**：硬件编码器（自动/NVENC/AMF/QSV/VideoToolbox）、输入注入方式（`SendInput` / 虚拟 HID / 硬件 HID） |

*(注：`账号与安全` 页统一管理修改密码、已登录设备会话踢下线、只读显示自建服务地址，以及管理员的开放注册开关。)*

### 5.3 桌面端 vs Web 端功能差异清单

| 对比维度 | 桌面客户端（Tauri 同安装包：控制端 + 被控端） | Web 控制端（Go 服务端内嵌：纯浏览器控制端） |
| :--- | :--- | :--- |
| **侧边栏结构** | 4 项（`我的设备` / `串流与输入` / `本机被控` / `账号与安全`）+ 底部本机服务状态卡 | 3 项（`我的设备` / `串流与输入` / `账号与安全`），**彻底隐藏 `本机被控` 与底部本机状态卡** |
| **智能鼠标体验** | **桌面独占原生增强**：原生 Raw Input、2~4ms 高回报率微聚合、被控端光标状态驱动的**无感自动切换**、退出锁定自动对齐光标 | 受浏览器沙盒限制：点击画面启用 `Pointer Lock` + `Keyboard Lock` 保持全程锁定，长按 `Esc` 退出锁定（隐藏桌面端原生项） |
| **被控与系统能力** | 登录即注册可被控、系统托盘（Tray）后台常驻、锁屏/UAC 守护、虚拟屏、被控端桌面角落非阻塞「正在被控 · 一键断开」浮条 | 仅作为控制端发起连接，永不注册本机，无需安装 |
| **剪贴板同步** | 系统级后台监听，无感双向自动同步 | `navigator.clipboard` 聚焦/粘贴触发同步 + HUD 一键同步按钮兜底 |

### 5.4 双向剪贴板同步（文本 + 图片）
- **默认策略**：同账号设备间**默认开启**双向同步（被控端不设多余二次授权开关，仅在控制端偏好与悬浮 HUD 中提供随手关闭/暂停开关）。
- **传输协议**：复用有序可靠通道 `ctrl-reliable`（DataChannel），支持 UTF-8 文本与 PNG 图片（单次上限 5MB 防卡顿），携带内容 SHA-256 摘要做**防回环校验**（刚写入本地的远端内容不触发反向回传）。
- **桌面端实现**：监听系统剪贴板变更事件（Windows `AddClipboardFormatListener`、macOS `NSPasteboard.changeCount`、Linux X11/Wayland）。
- **Web 端实现**：通过 `navigator.clipboard` 在页面聚焦或 `Ctrl/Cmd + V` 时自动读写，配合悬浮 HUD「一键同步剪贴板」按钮兼容部分浏览器的后台权限限制。

---

## 6. 技术栈与推荐目录结构

### 核心技术选型
- **服务端**：Go 1.24+、`gorilla/websocket` / `coder/websocket`、SQLite（`modernc.org/sqlite` 纯 Go 免 CGO）、`embed` 内嵌前端、`coturn`（Docker Compose 编排）。
- **共享前端**：React 18 + TypeScript + Vite + **shadcn/ui + Tailwind CSS**（现代极简风格，支持明亮 / 暗黑自动跟随系统与手动切换；全屏串流悬浮 HUD 保持深色半透明毛玻璃）。
- **桌面同安装包**：Tauri v2（Rust 核心 + WebView2/WKWebView/WebKitGTK），Windows 侧使用 `windows-rs` + `webrtc-rs`（或 `libdatachannel` FFI）+ NVENC/AMF/QSV 硬编。

### 推荐仓库结构

```text
XDesk/
├── DESIGN.md                     # 本文档
├── docker-compose.yml            # xdesk-server + coturn 一键自建编排
├── server/                       # Go 自建服务端（内嵌 web/dist）
│   ├── cmd/xdesk-server/         # 主入口（embed 前端 + HTTP/WS 服务）
│   └── internal/
│       ├── auth/                 # 账号注册、登录、JWT 鉴权
│       ├── device/               # 设备注册、心跳、在线状态与能力同步
│       ├── signaling/            # WebSocket 信令与 SDP/ICE 转发
│       └── store/                # SQLite 存储层
├── web/                          # 共享前端（同时供 Server 内嵌与 Tauri 打包）
│   └── src/
│       ├── pages/                # 登录页、设备墙、串流预设、账号设置
│       ├── stream/               # WebRTC 播放器、Pointer Lock、状态统计 HUD
│       └── stores/               # 设备列表与用户状态
├── client/                       # Tauri v2 统一桌面端（控制端 + 被控端同安装包）
│   ├── src-tauri/
│   │   ├── src/
│   │   │   ├── controller/       # 原生 Raw Input 捕获、高回报率聚合、光标对齐
│   │   │   ├── host/             # 采集 -> GPU 硬编 -> WebRTC 推流 -> 输入注入
│   │   │   ├── smart_mouse/      # GetCursorInfo / GetClipCursor 4 信号检测
│   │   │   └── service/          # Windows Service 守护（锁屏 / UAC）
│   │   └── tauri.conf.json
└── .github/workflows/            # GitHub Actions 云打包（注入自建域名自动出多端安装包）
```

---

## 7. 分阶段开发路线图

- **Phase 1 — MVP 闭环（服务端 + Web 控制端 + Windows 基础串流）**
  - 完成 `xdesk-server` 账号/设备同步/信令 + `coturn` 编排，内嵌共享 Web 前端（含明亮/暗黑自动主题）。
  - 完成 Windows 被控端 DXGI 采集、H.264/H.265 硬编、WebRTC 推流、基础键鼠注入与文本剪贴板同步，实现浏览器登录即玩。
- **Phase 2 — 同安装包、智能鼠标与完整剪贴板**
  - 集成 Tauri v2 统一安装包与 GitHub Actions 构建流（编译期注入自建域名）。
  - 落地控制端 Raw Input、回报率微聚合、被控端 4 信号光标检测、非对称防抖与退出光标对齐，补齐系统级文本/图片双向剪贴板同步。
- **Phase 3 — 生产级打磨与多端完善**
  - Windows 拆分 SYSTEM 权限后台服务（解决锁屏/UAC 黑屏）、集成虚拟显示器驱动（息屏/无显示器串流）。
  - 补齐 macOS（ScreenCaptureKit）与 Linux（PipeWire）被控端，以及可选硬件 HID（ESP32-S3/RP2040）旁路接口。
