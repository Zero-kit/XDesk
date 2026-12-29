# XDesk 架构与设计文档

> **XDesk** 是一款面向多端多系统的开源自建低延迟远程桌面与游戏串流系统，提供同账号自动同步、原生低延迟硬解、FPS 智能鼠标与跨端一致的 **shadcn/ui** 界面。

---

## 1. 核心原则与项目目标

1. **统一使用当前结构与协议**。安装过的服务端数据库通过启动时的版本迁移保留用户数据。业务代码使用当前数据库结构，客户端与服务端按当前协议配套部署。
2. **完全开源可自建**：不依赖第三方商业账号或中继服务，所有信令、设备状态、STUN/TURN 与 WS 中继均由用户自行掌控。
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
  - **连接入口**：HTTP、HTTPS、WS 和 WSS 默认共用一个 TCP 端口。每个部署可离线生成独立的自签名服务器证书，也可指定受信任的证书链和私钥。客户端默认校验 HTTPS 服务器身份，公网部署建议只开启 HTTPS 和 WSS。
  - **账号、设备与审计中心**：JWT 鉴权、用户注册/管理、设备归属校验、在线心跳、硬件元数据同步、预览图缓存与操作审计日志。
  - **SQLite 启动初始化**。空库使用完整结构。已支持的旧库按 `PRAGMA user_version` 在同一个事务中逐版本升级，校验通过后提交。缺失的必需表、字段、索引或触发器会在启动时报告。外键和忙等待等连接级设置应用于 SQLite 的每条连接。版本范围和恢复步骤见[部署指南](docs/deployment.md#升级与数据备份)。
  - **容器文件权限**。运行用户为 UID 10001，服务端二进制由 root 拥有，应用数据写入 `/app/data`。
  - **信令网关**：转发 `rtc.offer` / `rtc.answer` / `rtc.ice` / `quic.offer` / `quic.answer` / `relay.request` 及设备远程指令。
  - **内置 STUN/TURN 与 `/ws/relay` 中继**：默认与 HTTP 共用同端口（TCP+UDP `:8080`，TURN 转发 UDP `49152-49252`）；内置 `pion/turn` 支持 Peer IP 过滤；仅 TCP 可达网络（如单端口 `frp`）下自动降级为 `/ws/relay`（优先级队列 + 心跳保活）。
  - **内嵌 Web 控制端**：通过 Go `embed` 打包共享前端静态产物，单二进制即可提供完整 Web 控制台与串流入口。
- **`XDesk` 统一桌面端（Tauri v2 Rust + Go sidecar）**
  - **Rust 外壳 (`client/src-tauri`)**：单实例管理、系统托盘、自更新、macOS 权限与签名、Windows 服务与虚拟显示器驱动（VDD）安装、窗口作用域的本地文件授权、本地回环 IPC。
  - **被控端 sidecar (`xdesk-host`)**：采屏、硬编（macOS ScreenCaptureKit + VideoToolbox；Windows DXGI / `gfxcapture` + AMF/NVENC/QSV/MFT；Linux X11/Wayland PipeWire + FFmpeg）、4 信号光标状态检测、输入注入、双向剪贴板、文件管理与远程终端。
  - **Windows 客户端权限与自启**。窗口进程使用 `asInvoker`，声明 Windows 10/11 兼容性与每显示器 DPI 感知。登录自启由 `HKCU Run` 注册，旧计划任务在具备权限且确认属于同一安装时迁移。服务安装、修复和卸载仅对一次性操作按需提权，令牌经受访问控制的会话内共享内存交接。
  - **Windows 被控服务文件权限**。服务日志和服务凭据分别位于 `%ProgramData%\XDesk-Service-Logs` 和 `%ProgramData%\XDesk-Service-Credentials`，访问权限限定为系统和管理员。服务及其工作进程使用凭据文件引用作为启动参数。新写入的凭据由 Windows 本机 DPAPI 加密；读取仍校验 ACL。旧格式可继续启动，匹配的服务同步或修复通过 SCM 配置事务替换凭据引用。桌面会话描述文件 `host-sessions.json` 在交互用户的配置目录发布，访问权限限定为该用户和系统。
  - **Windows 服务日志与设备身份**。服务和工作进程串行轮转日志，常规归档被占用时使用带时间戳的归档并保留最近三份。无法归档时临时写入标准错误。服务绑定统一比较 URL 协议和主机名的大小写，设备身份读取兼容服务原地址对应的旧文件。
  - **原生控制端 sidecar (`xdesk-viewer`)**：macOS Cocoa + VideoToolbox、Windows Win32 + D3D11 + MediaFoundation、Linux SDL2 + FFmpeg（VA-API/NVDEC/软解），支持独立多屏窗口与工具窗口。收到终止信号或桌面父进程管道断开时，原生事件循环会关闭窗口并返回会话清理。
- **`XDesk` Android 端（Kotlin + Jetpack Compose + `gomobile`）**
  - 通过 `server/pkg/mobilecore` 打包为 `xdeskcore.aar`（`arm64` + `amd64`）。
  - 控制端支持触控板/直触、虚拟按键、手柄、画质/多屏切换与仅观看模式；被控端支持 MediaProjection 屏幕共享（仅观看模式）。

---

## 3. 传输与协议设计

采用 **「QUIC 直连 → WebRTC（P2P/TURN）→ `/ws/relay` 单端口中转」** 三级传输链路，并支持中转快速建连与后台无感直连升级（详见 [docs/p2p-transport-architecture.md](docs/p2p-transport-architecture.md)）：

### 3.1 控制面信令（WebSocket over TLS）

信令连接使用单次有效的短期票据，按账号和服务端限制未用票据数量。信令队列满时关闭慢连接，由客户端重新建连。

- `device.register` / `device.heartbeat`：设备注册、在线状态、显示器列表与编码能力上报。
- `quic.offer` / `quic.answer`：原生客户端/Android 局域网与公网双栈 QUIC 直连（ALPN `xdesk-quic`）。桌面被控端在应答写入信令后才等待握手，写入失败时立即关闭本次探测的 UDP 监听。
- `rtc.offer` / `rtc.answer` / `rtc.ice`：WebRTC P2P / TURN 会话协商。被控端和 Android 投屏先发送应答，再按入队顺序发送候选。ICE 回调只向有界队列追加候选，发送失败时关闭本轮信令队列。
- `relay.request`：单端口 TCP `/ws/relay` 兜底中转（支持桌面串流、`workspace`、`files`、`terminal`、`port_forward` 模式）。

### 3.2 媒体通道
- **视频**：优先 H.265 / AV1，H.264 兜底；禁用 B 帧，按需支持 H.264 4:4:4 清晰文字模式与自适应码率（ABR）。AV1 以两端实际能力为准。HDR10 需通过采集、转换、HEVC Main10 编解码和显示能力检查，不满足时回到 SDR。
- XDesk 信令和媒体封装只维护当前格式，各端配套部署。用字段、长度、序号及编解码能力校验输入。
- **音频**：Opus 实时传输（Windows WASAPI、macOS CoreAudio、Linux PulseAudio/SDL2、Web AudioWorklet）。Go 原生查看器可解码最长 60 毫秒的音频包，缺包时按上次成功解码的样本数补偿。
- **桌面主机 WebRTC 发包**。视频按入队顺序取单调时钟，积压恢复时保留仍可用的关键帧与参数集。Opus 在批量到达时保持 20 ms 节奏，偏差超窗时向单调时钟对齐。详见[串流恢复对照测试](docs/stream-recovery.md#发送端积压)。
- **Wayland 采集管道**。GStreamer 的本地 multipart 输出按已配置的边界同步，校验头部与帧长度，收齐一个视频访问单元即可交付。首帧超时日志会附上有长度上限的采集子进程错误输出。
- **Wayland 本地控制**。Portal 输入事件和取 PipeWire 文件描述符的请求共用写锁，等待描述符回复期间仍可发送输入。GStreamer 实时控制握手最多等待 5 秒，成功后清除握手期限。
- **桌面采集状态**。编码器回调按采集代次更新已确认状态，控制通道发送在采集状态锁之外串行执行。切换显示器时，目标刷新率与发给观看端的显示器列表来自同一份枚举快照。
- **帧率与编解码协商**。已运行的前台采集在帧率偏好变化时才查询当前输出的刷新率。查询在采集状态锁外执行，返回后复核显示器与采集代次。原生 Viewer 通过 SDP 中的 `apt` 关联视频 RTX 与已支持的媒体载荷，保留 `rtx-time` 等参数。AV1 的显示器上限可在首次读取显示器能力时补齐。
- **组合键与手柄反馈**。主机普通组合键沿用键鼠输入的权限与按键归属，仅释放此次组合键临时按下的键。虚拟手柄首次写入失败时释放全局槽位，失败状态保留在本会话的对应手柄上，显式重置后可重试。Windows 查看器根据定时器代次隔离停止前的震动回调。

### 3.3 双路数据通道（WebRTC DataChannel / QUIC Streams / WS Relay）
| 通道 | 可靠性 | 用途 |
| :--- | :--- | :--- |
| `input-rt` | 非有序、不可靠 | 鼠标相对位移 $(\Delta x, \Delta y)$、带序号的绝对移动、滚轮、手柄高频状态（紧凑二进制帧） |
| `ctrl-reliable` | 有序、可靠 | 键盘 Down/Up、绝对坐标点击、剪贴板、智能鼠标状态、显示器切换、`Ctrl+Alt+Del`、文件/终端协议 |

绝对移动与定位点击按[信令与控制协议](docs/p2p-transport-architecture.md#信令与控制协议)共享序号。旧移动不会覆盖新点击的位置。相对移动保持 5 字节。

**桌面文件剪贴板**。macOS 在同一个原生线程执行文件剪贴板的发布和读取。两端支持时，复制普通文件只发送名称、大小和临时 ID。目标系统读取文件剪贴板时再请求内容，通过可靠控制通道分片发送，接收端校验 SHA-256 后提供临时文件路径。被控端须开启「允许文件管理与传输」，仅观看模式停用文件剪贴板。当前适配 Windows、macOS 和 Linux X11。Wayland 下依赖桌面和文件管理器的 XWayland 剪贴板桥接。每次最多 32 个普通文件，受现有文件传输大小上限约束。

**被控端文件落盘**。上传完成并校验 SHA-256 后，优先使用系统的无覆盖重命名。有硬链接支持时，可以先独占发布目标名称，再移除临时名称。两种原语都不可用时，上传用独占创建和校验复制兼容外置卷，写入过程中目标可见。文件管理器的重命名保留无覆盖约束，卷不支持时返回错误。

**被控端图片剪贴板**。会话传输 PNG，单图上限 4 MiB。Windows 同时发布 PNG 和标准 CF_DIB，优先读取 PNG，缺失时将支持的高彩位图转换为 PNG。macOS 在解码 TIFF 前检查源数据大小和首张图的像素尺寸。Linux 优先使用 XFixes 或 Wayland 剪贴板变更通知，通知不可用时降低轮询频率。关闭会话剪贴板订阅后停止监视。Linux 被控端从剪贴板工具最多读取 128 KiB 的文本。超限时终止并回收读取进程，跳过同步。

Windows Viewer 在分配区边界内读取文本，每次最多扫描 256 Ki 个 UTF-16 码元。系统键钩子将拦截的按键与普通键盘、按钮和滚轮事件交给同一个有界队列。队列饱和时使待发送输入失效并复位远端输入。macOS Viewer 在没有有效窗口会话时结束菜单回调。

---

## 4. 「智能鼠标」设计

1. **被控端 4 信号检测（Windows）**：`GetCursorInfo()` 显隐检测（主信号）、`GetClipCursor()` 裁剪区域检测（辅助）、中心复位检测（兜底 1）、透明光标 Alpha 检测（兜底 2）。
2. **非对称防抖**：自由态 → 锁定态 0ms 立即生效；锁定态 → 自由态 30~50ms 防抖并附带远端坐标 `(x, y)`。
3. **控制端响应**：
   - 桌面原生端：启用 Raw Input（`WM_INPUT` / macOS `CGEvent` delta）、2~4ms 高回报率微聚合、退出锁定时自动对齐远端光标。
   - Web 端：通过 `requestPointerLock({ unadjustedMovement: true })` + `Keyboard Lock API` 适配浏览器沙盒。
4. **仅观看模式（View-Only）**：支持从设备卡下拉菜单或会话内快捷键切换，进入时自动释放已按住的键鼠/手柄状态，屏蔽所有输入与剪贴板发送，保留多屏切换与观察能力。Web 串流默认保留本机指针，用户可在观看设置里选择远端光标。
5. **输入结束与恢复**：关窗前通过当前连接释放已按住的输入。失焦、切换显示器或断线时清除待发位移和触控手势。Web 端申请锁定指针时暂停绝对定位，授权点击由本机处理。
6. **切屏与 Wayland 光标层**。捕获区域变化时重置中心回弹探测，解锁防抖期间保留上一次坐标。光标位置在释放采集状态锁后发送，正在发送的位置先于对应的停用回执。最新状态成功发送后再继续发送位置。macOS 由 AppKit 主线程采集光标，后台调用最多等 40 ms。RGBA 转换为非预乘 Alpha 时钳制颜色通道。Windows 同句柄光标约每 150 ms 重新采样，像素和热点相同时复用已编码图像。X11 空闲输入连接通过 XGB 的往返同步交付已排队的输入，X11 文本注入按字符数计算截止时间。

---

## 5. 页面与功能规划

### 5.1 核心产品原则
- **界面语言** 默认跟随系统，可在登录页和主界面选择简体中文或英语，详见 [docs/i18n.md](docs/i18n.md)。
- **同账号免确认直连**：同一账号名下设备默认互信，通过「本机被控」单向总开关控制是否允许被反控。
- **首次接入**。Web 连接当前站点。管理员可在初始化向导确认并复制其他设备的接入地址。桌面端在未保存地址且默认回环地址不可用时直接展开配置。桌面和 Android 通过 `/api/health` 检查后保存地址。省略协议时使用 HTTPS。Android 通过 HTTP 发送凭据前需先测试并保存该服务地址。详见[新手指引](docs/onboarding.md#21-入口与触发时机)。
- **服务器证书**：桌面和 Android 登录页的「忽略 HTTPS 证书校验」默认关闭。开启后仅对指定的 HTTPS 服务地址生效。关闭并测试保存成功后，新连接恢复正常校验。该设置不影响客户端自更新的证书和下载来源校验。

隐私模式同时管理本机显示和输出音量。启用前把原状态交给独立恢复进程，Host 异常退出后由恢复进程按目标重试恢复。恢复进程握手期间可继续清除已恢复的记录。管道重建时重发仍待恢复的记录。隐私启用期间暂停设备预览采集，信令仅在成功发送后记录已同步的状态。

被控端启动重试在上下文取消时直接退出。Windows 父进程监控等待进程句柄和取消事件。Windows 服务工作进程在当前输入桌面上采集设备预览，无法附着时取消本次抓图。Windows 主机启动时初始化每显示器 DPI 感知，远程绝对指针使用同一份 DXGI 物理坐标快照中的显示器和虚拟桌面范围。虚拟屏路径查询遇到拓扑变化造成的缓冲区不足时，重新读取尺寸并有限重试。

Windows 原生查看器同一时刻处理一个操作确认框。当前弹窗打开期间再次触发的确认请求直接取消。确认移除副屏时重新检查该屏幕是否可移除以及会话是否仍允许控制。

设备页发起重启或关机时，Host 校验命令关联 ID，停止接收新会话，关闭现有会话并尝试恢复显示、声音和输入，再提交操作系统电源请求。

### 5.2 页面与模块职责
| 模块 | 适用端 | 核心职责 |
| :--- | :--- | :--- |
| **我的设备 (`DevicesPage` / `DevicesScreen`)** | Web + 桌面 + Android | 设备卡片、在线筛选、星标收藏、分组/备注、预览图刷新、**控制模式 / 仅观看**连接、WOL 唤醒、远程重启/关机/更新、快捷打开工具窗口 |
| **独立工具窗口 (`workspace` / `files` / `terminal`)** | Web + 桌面 | 多屏与远程应用启动台、双栏文件管理（断点续传/校验）、多标签远程终端（xterm） |
| **端口转发 (`port_forward`)** | 仅桌面端 | 管理后台 TCP / UDP 转发规则，默认监听 `127.0.0.1`，可按规则显式监听 `0.0.0.0`。被控端单独开放转发权限并校验目标 |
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
- **原生查看器交互**。macOS 性能卡为九项指标和 30 秒帧率曲线分别留出空间，回退原因出现时增加一行高度。工具栏按钮禁用或隐藏时清除悬停效果。Linux 会话菜单与传输切换共用手动重连流程，显示器无可用管理操作时给出状态提示。

### 6.2 技术栈
- **服务端**：Go 1.26+、`gorilla/websocket`、`pion/webrtc/v4`、`pion/turn/v4`、`quic-go`、`modernc.org/sqlite`（纯 Go 免 CGO）、`embed` 内嵌前端。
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

### 6.4 官网与发布

静态官网通过预生成的稳定版和预览版清单展示下载。清单请求使用可取消的 8 秒超时。文档按纯文本呈现部署片段，复制优先使用浏览器剪贴板接口，接口失败后尝试兼容复制。

Windows MSI 先停止本安装目录关联的服务和进程，再移除旧包并安装文件。停服状态由 Windows Installer 的提交与回滚动作恢复。MSI 按前三段产品版本比较，第三段使用跨预览版与正式版递增的 Android 构建号。

Go CI 检查全部服务端发布目标、无 CGO sidecar 和 Windows GPU 诊断工具。Tauri Rust 的 CI 覆盖 Linux、Windows 和 macOS。发布流水线在草稿阶段逐件上传资产并进行有限重试，校验时读取所有资产页。正式版在准备阶段要求同一提交存在 `main` CI 记录，公开前要求该运行成功。公开更新说明过滤内部发布 trailer。本地 macOS 打包分别签名内置程序，最后签外层应用。受限虚拟 HID 权限由独立的授权版打包流程处理。详见[本地构建与发布](docs/development.md)。

---

## 7. 演进路线图

1. **协作与安全扩展**：评估临时分享链接（免登录 Web 协作/仅观看）和账号 TOTP 2FA。
2. **生态覆盖**：探索 iPad / iOS 控制端适配（Safari WebCodecs 专项优化或基于 `gomobile` 复用核心层）。

## 8. 专题文档索引

| 文档 | 内容 |
| --- | --- |
| [工程规范与发布契约](docs/engineering-standards.md) | 工程评审、预览验收、正式版公开及审批门禁 |
| [设备更新管理](docs/update-channel-policy.md) | 渠道策略、静态清单与持久化远程安装任务 |
| [用户偏好与规则同步](docs/user-preferences-sync.md) | 账号级偏好、设备星标、端口转发规则模板与移动端按键方案云同步 |
| [P2P 与传输层演进](docs/p2p-transport-architecture.md) | 传输架构、通道选择和演进方案 |
| [虚拟显示器](docs/virtual-display.md) | 虚拟屏的配置、使用和排查 |
| [本地端口转发](docs/port-forward.md) | 桌面端本地 TCP / UDP 端口转发页面、权限模型、三链路承载与生命周期契约 |
| [新手指引与安装包体验](docs/onboarding.md) | 全 5 端首次初始化、使用指引与环境体检、浅色极简安装包及统一更新体验 |
| [串流恢复](docs/stream-recovery.md) | 弱网、断流和恢复场景对照测试 |
| [跨端功能矩阵](docs/feature-matrix.md) | 各端能力、交互入口和快捷键 |
| [中英文界面](docs/i18n.md) | 各端语言资源与维护规则 |
| [串流控件动效](docs/motion.md) | 跨端动效令牌与同步方式 |

文件传输、远程终端、WOL 唤醒、审计日志和会话管理继续由本总纲和跨端功能矩阵说明。较大重构、跨端协议变更或新增复杂状态流转时，再为对应业务建立专题并补入索引。
