# XDesk 串流性能优化计划

[总体架构](../DESIGN.md) · [串流性能测试](stream-performance.md) · [串流恢复](stream-recovery.md) · [P2P 与传输层](p2p-transport-architecture.md) · [Phase 0 审计报告](streaming-perf-audit.md)

目标：**降低延迟、改善弱网卡顿，同时保持画质**。覆盖 Windows、macOS、Linux、Web 与 Android 全平台。

## 原则

1. **先量后改**：每项优化以阶段 0 基线数据验证收益。
2. **画质护栏**：同码率下 VMAF 下降控制在 1 点以内，超出则回滚或作为可选开关。
3. **灰度切换与清理**：新路径通过特性开关灰度放量；旧路径在新路径通过全量基准前保留，达标后统一删除。
4. **软件编码兜底规划**：OpenH264 目标为 H.264 Constrained Baseline 4:2:0 SDR。生产接入前需按平台与版本固定可信摘要，官方源和管理员镜像统一使用 HTTPS，下载、解压及复用缓存时均需校验对应内容。摘要缺失或校验失败时停止加载。
5. **版权与合规**：若未来启用双许可，需先确认贡献者版权归属（仓库当前无 CLA / `CONTRIBUTING` 文件），并在商业化前完成法务终审。

## 现状基线

| 领域 | 当前状态 |
| --- | --- |
| Windows 编码 | DXGI DDA + D3D11 + MFT，默认 GOP 10 秒，按需请求 IDR |
| macOS 编码 | ScreenCaptureKit + VideoToolbox，实时、无 B 帧，默认 GOP 10 秒 |
| QUIC 直连（`qstream`） | 默认按 GOP 发送可靠视频流。每帧独立流由双端协商启用。拥塞检测结合写入耗时、梯度与震荡，音频使用独立 FEC |
| WebSocket 中继 | 视频队列支持丢帧并回送关键帧请求 |
| 解码与渲染 | 原生 viewer 已有 Windows D3D11/MFT、macOS VideoToolbox、Linux SDL2 + `libavcodec`（VA-API/NVDEC/软解）；Web 在 WS 中继路径使用 `VideoDecoder`（WebCodecs）+ WebGL + OffscreenCanvas/Worker，直连路径使用 `RTCPeerConnection` |
| Linux 采集与编码 | X11/KMS 走 FFmpeg 子进程 + AVI 管道；Wayland 走 GStreamer + Python 脚本 |
| Android 与光标 | Android 通过 `gomobile` 将 `server/pkg/mobilecore` 打成 AAR，共享 Go 的 `qstream` / `pion` / `relay`，同时作为投屏发送端（`screen_host*.go`、`ScreenShareService.kt`）；光标已有 `remote_cursor` 与 `cursor_overlay` |

> **FFmpeg 边界说明**：编码端**目标形态**将移除外部 `ffmpeg` 命令行子进程与 AVI 管道，改为在 Windows / Linux 上采用 **纯 LGPL 动态库版 `libavcodec`（不含 `--enable-gpl` / `libx264`）进程内零拷贝调用 NVENC / AMF / QSV / VAAPI**，无硬编兜底使用 **Cisco OpenH264（BSD-2）**。**当前过渡期内，现有 Windows MFT 与 FFmpeg CLI 仍保留为默认/兼容回退，待新路径在真机完成全量基准验收后统一移除。** Linux 原生 `xdesk-viewer` 的 `libavcodec` 硬件解码继续保留。如后续弱网实测需要更细粒度的 RFI/LTR，可在统一 `Encoder` 接口下仅为 NVIDIA 挂载基于官方 MIT `NvEncoderD3D11` 的轻量插件。

---

## 阶段 0：可观测性与基线（第 1–3 周）

- **端内分段**（各自本地单调时钟）：采集 → 编码完成 → 发送入队；收包 → 解码完成 → 渲染。
- **网络段**：使用 RTT/2 与中继记录的转发驻留时间，避免跨机器直接相减单调时钟。
- **总延迟校准**：双屏对拍或高速相机抽样校准软件统计。
- **核心指标**：端到端 P50/P95/P99、丢包、丢帧、关键帧频率与大小、卡顿次数与时长、目标 vs 实际码率。
- 在现有 `routeTelemetry.ts`、`qstream/recovery.go`、`viewer/video_watch.go` 之上补齐指标。
- **测试矩阵**：`{直连 QUIC, 中继 WS, WebRTC}` × `{无损, 1%, 5% 丢包, 100ms RTT + 抖动}` × `{Win, Mac, Linux, Web, Android}`（`tc netem` / Network Link Conditioner）。
- **画质基线**：固定素材（文本滚动、视频、游戏、IDE），记录 VMAF / SSIM。
- **解码与渲染审计**：核查现有各端队列深度、CPU 回读、vsync/Present 模式与 `decoder_queue.go` 丢帧策略。
- **完成标准**：形成每条路径的延迟分解、卡顿与画质基线，基准脚本可重复运行（夜间任务）。

## 阶段 1：参数级修复（与阶段 0 并行，第 2–4 周）

- **放宽 GOP**：将 Windows MFT 与 macOS 的固定短 GOP 改为长 GOP + 按需 IDR。**前置校验**：先确认 `qstream/recovery.go` 与 `relay_video.go` 的按需 IDR 请求链路足够快且不丢请求，再放宽 GOP。
- **编码参数审计**：确认各路径关闭 B 帧与 lookahead、启用低延迟预设与合理 VBV 大小；结合 VMAF 复核 `config/stream.json` 的 `qualityKbps` 各档位。
- **静止画面优化**：静止时降帧率，静止后补一次质量刷新。
- **拥塞与丢帧**：改进 `qstream/host.go` 拥塞检测与 `relay_video.go` 丢帧策略。
- **完成标准**：对比基线延迟下降，周期性码率尖峰消失，VMAF 达标。

## 阶段 2：传输层双轨架构与拥塞控制（第 3–9 周）

采用**双轨策略**，作为丢包恢复能力的前提：

- **轨道一（弱网 / 跨公网 / Web）**：走 **WebRTC RTP**（WS 中继兜底）。`pion` 已覆盖原生、Web 与 Android，自带分片、NACK、RTCP 与 ICE/TURN。浏览器 WebRTC 对 H.265 / HDR10 / 4:4:4 的支持差异通过能力协商与自动降级处理。
- **轨道二（好网 / 局域网 / 原生与 Android 高画质）**：保留 **QUIC `qstream`**，承接 H.265、HDR10 与 4:4:4 场景。弱网改进优先评估「每帧/短周期独立 QUIC Stream + 超时 `CancelWrite` + 改进 ABR」。
- **恢复与传输匹配**：NACK、视频 FEC 与 RFI 仅在不可靠传输路径上启用；可靠流（TCP/WS、单向可靠 QUIC stream）保持精简队列与快速丢帧，避免冗余 FEC。
- **选轨与切换**：阶段 2 先实现**建连时按网络探测选轨 + 防抖降级后重连切换**，原生端切换阈值依据阶段 0 实测数据确定；会话中途无缝热切列为后续可选。
- **拥塞控制与通道**：基于延迟梯度 + 丢包 + 接收端反馈（GCC/BBR 思路）与发包 pacing；直连优先、中继节点就近；音频保持独立低延迟通道。
- **协议版本与能力协商**：覆盖 Web、原生桌面与 Android（含投屏发送端），保障跨端兼容。
- **中继评估**：依据阶段 0 数据评估 WS 中继延迟，决定是否投入中继协议替代。
- **完成标准**：弱网下 P95 延迟与卡顿时长下降，码率收敛稳定，无明显振荡。

## 阶段 3：进程内零拷贝采集与编码管线（目标架构，第 4–14 周，分平台串行推进）

> **当前状态**：[C11 媒体原型](../server/media/xdesk_media/README.md)提供可选的 Windows D3D11、Linux X11 和 Wayland PipeWire 进程内编码，按平台和设备选择 NVENC、AMF、QSV、VAAPI 或 OpenH264，Linux CI 通过 Xvfb 验证切换码率后的关键帧，并用模拟表面验证 Wayland 的格式协商和帧交接。生产路径继续使用 Windows MFT / FFmpeg CLI 和 Linux FFmpeg CLI / Wayland GStreamer。

能力验证分三步。先枚举当前库注册的编码器，再按设备、帧池和目标参数初始化会话，收到非空视频包后才记录该会话的实际输入配置。目标帧率、码率和缓冲参数需要在目标设备上验证持续吞吐、画质和延迟。在线码率变更需后端确认生效，原型目前要求重新打开会话。

### 3.1 Windows（第 4–10 周）
1. 采集：DXGI DDA / WGC 纹理留在显存（`ID3D11Texture2D`），颜色转换由 D3D11 Shader 完成，经 `AV_PIX_FMT_D3D11` 零拷贝送入进程内 LGPL `libavcodec`（`h264/hevc/av1` × `nvenc/amf/qsv`）。
2. 统一支持：在线码控、按需 IDR、intra refresh、4:4:4、10-bit HDR10、AV1/HEVC/H.264 与独立光标通道。
3. **可选增强**：在统一 `Encoder` 接口下按需为 NVIDIA 挂载基于官方 MIT `NvEncoderD3D11` 的薄插件以启用 RFI/LTR；无硬编时自动回退 OpenH264。
4. 全量基准达标后，删除 `capture_ffmpeg_windows.go`、`windows-ffmpeg.json` 及外部 `ffmpeg.exe` 下载打包流程。

### 3.2 Linux（独立排期，第 8–14 周）
- 优先替换最脆弱的采集编码链路，不与 Windows 绑定同一里程碑。
- 已接入可选的 Wayland Portal → PipeWire DMA-BUF → VAAPI VPP → H.264 硬编。Linux 原生 Viewer 可将 VAAPI 解码表面导入 EGL。两端的原始视频帧路径仍待硬件验证。KMS 直接采集、CUDA/NVENC 互操作与其他编码格式未覆盖。
- 达标后删除编码端 `ffmpeg` 子进程候选链、AVI 解析及 Wayland Python 脚本。`xdesk-viewer` 的 `libavcodec` 硬件解码继续保留。

### 3.3 macOS（第 6–12 周）
- 保持 ScreenCaptureKit + VideoToolbox。
- 核查低延迟码控标志，补齐 intra refresh 与按需 IDR；因系统无公开 RFI/LTR API，恢复策略以 intra refresh 与快速关键帧为主。

### 3.4 Web 与 Android
- **Web**：审计现有 WebCodecs/WebGL 路径的队列深度与渲染节拍（WS 中继路径）；审计 WebRTC 路径的 jitter buffer。
- **Android**：Go 侧传输层改动经 AAR 使观看端顺带受益；协议头与能力协商同步覆盖 Android 投屏发送端（`screen_host*.go`、`ScreenShareService.kt`）。4:4:4 / 10-bit 仅在解码端明确上报硬解支持时启用。

## 阶段 4：恢复机制（随各平台管线交付）

- **前提**：已具备对应不可靠传输路径与平台原生编码器。
- **机制**：intra refresh → RFI/LTR（NVIDIA 可选 MIT `NvEncoderD3D11` 插件）→ 视频 FEC（规划在不可靠视频通道上评估关键帧与刷新帧冗余，目标上限 30%）→ 解码端错误隐藏与快速恢复。
- 不支持的硬件自动回退至按需 IDR。
- **完成标准**：5% 丢包下卡顿时长较基线显著下降（具体目标以基线实测标定），关键帧带宽尖峰消除。

## 阶段 5：解码与渲染收尾（第 16–22 周）

- 基于阶段 0 审计结果修复缺口：CPU 回读、vsync/Present 模式、解码缓冲深度、过期帧丢弃；Linux 解码渲染优先采用 OpenGL/EGL Shader 或 `libplacebo`（LGPL）零拷贝，CPU 色彩转换兜底以 Google `libyuv`（BSD-3）替代手写循环。
- 验证 4:4:4 在各平台的硬解覆盖，按解码端能力自动降级。

## 阶段 6：灰度与收尾（第 22–28 周）

- 灰度放量，持续监控延迟、卡顿与画质回归。
- 达标后统一删除旧编码路径与编码端 FFmpeg 相关构建/打包配置，同步更新 `README.md` 与 `DESIGN.md`。

## 远期可选

- **多 slice 编码**：预计收益约 2–4 ms，会降低压缩率并扩大协议面，在其余阶段完成后按需评估。
- **会话中途双轨无缝热切**：在建连选轨与防抖降级切换稳定后按需评估。

---

## 当前实际完成度清单

状态标记约定：**默认生效**（生产路径默认运行）、**实验可用**（双端或端内开关已接通，默认关闭）、**独立原型**（单独编译与测试）、**规划中**、**待接入**、**待实机验证**。

| 模块 | 状态 | 说明与环境变量 |
| --- | --- | --- |
| 端内分段延迟统计（Host/Relay/Viewer/Web/原生 HUD） | **默认生效** | 已接入生产路径；`XDESK_RECOVERY_STATS=1` 开启详细恢复与分段日志 |
| 长 GOP（默认 10s）+ 静止 350ms 补质量刷新 | **默认生效** | Windows MFT 与 macOS VideoToolbox 已接入；`XDESK_GOP_SECONDS` / `XDESK_RECOVERY_BASELINE=1` 可回退基线 |
| macOS VT 速度优先 & Linux NVENC/VAAPI 低延迟标志 | **默认生效** | 已接入 `capture_darwin.m` 与 `capture_linux.go` |
| Windows DXGI/MFT 场景节流 | **实验可用** | 主机设置 `XDESK_SCENE_PACING=1` 启用，`XDESK_RECOVERY_BASELINE=1` 优先关闭。带宽触发降分辨率时，连续两个 500 ms 窗口各至多 5 次桌面变化则暂缓缩放，编码提交上限为 30 fps（≤3500 kbps 时为 20 fps），同时遵守用户帧率上限。窗口内第 6 次变化恢复原策略。 |
| QUIC 梯度/震荡拥塞检测升级 | **默认生效** | 已接入 `qstream/host.go` 生产路径 |
| 中继非参考帧精准丢弃 | **默认生效** | 已接入 `stream/relay_video.go`，队满时优先丢弃可丢非参考帧 |
| WS 中继缓冲复用 | **默认生效** | Gorilla 写缓冲池和有限容量的读缓冲池。转发队列持有缓冲直到写出或丢弃。协议与队列上限沿用原配置 |
| SQLite WAL 读写分离 | **默认生效（磁盘 WAL 库）** | 写事务仍走单连接。热路径单条读语句走最多四连接的只读池。内存库共用原连接。TURN 固定密钥在进程内复用，会话和设备授权仍从库读取 |
| macOS Core Audio Tap 重采样 | **默认生效** | 复用 ScreenCaptureKit 的 `AudioConverter`，转换在工作线程执行。48 kHz 直通 |
| macOS Core Audio Tap 事件唤醒 | **实验可用** | `XDESK_COREAUDIO_TAP_WAKE=1` 开启。夹具验证等待、收包和退出，实际音频设备仍待核验 |
| Windows Viewer 异步 MFT 事件唤醒 | **实验可用** | `XDESK_MFT_EVENT_WAKE=1` 开启。由 Media Foundation 回调通知渲染线程，Windows GPU 仍待验收 |
| Android 视频帧分类 | **默认生效** | Go 端共用 Annex B 分类，跨 JNI 传递关键帧、配置或普通帧标记。Android 继续使用系统 MediaCodec |
| Web 下载校验 | **默认生效** | 大于 1 MiB 的文件在 Worker 分批校验 SHA-256。浏览器无法启动 Worker 时分批在主线程校验 |
| 桌面文件落盘 IPC | **默认生效 / 待桌面实机验证** | 优先使用 Tauri 原生二进制请求。仅支持 postMessage 的 WebView 自动改用 JSON/Base64。每块带文件偏移，同一块重试只追加一次 |
| Web OPFS 下载暂存 | **实验可用** | 在支持 OPFS 的浏览器上用页面参数 `?xdeskDownloadSpool=1` 启用，适用于至少 32 MiB 的文件。写入失败时继续保留内存数据和已成功写入的分块。浏览器异常退出后可能残留站点私有临时文件 |
| Linux YUV444P→RGBA32 查表+展开优化 | **默认生效** | 已接入 `viewer/ui_linux_decode.c`（硬件解码 GPU→CPU 回读仍待阶段 5 消除） |
| Linux libyuv CPU 色彩转换 | **实验可用 / 待实机验证** | Host 在 `XDESK_MEDIA_X11=1` 内自动尝试 MIT-SHM 和 libyuv BT.709 BGRX→NV12。可分别用 `XDESK_X11_SHM=0`、`XDESK_LINUX_LIBYUV=0` 关闭。Viewer 仅在 `XDESK_LINUX_LIBYUV=1` 时尝试限幅 8 位 BT.709 4:4:4。系统库、符号或转换不可用时回退 |
| Linux Host X11 活动显示器探测 | **默认生效** | 用 xgb/randr 查询活动输出、CRTC 和模式时钟。保留已有显示 ID，优先使用主输出 |
| Linux Host Wayland Portal 直连 | **实验可用** | 启用进程内 Wayland 媒体时自动使用 godbus，其余路径默认 Python/Gio。`XDESK_WAYLAND_GODBUS=1` 或 `0` 分别强制选择 Go 或 Python。Sway 无头环境已验证 ScreenCast 首帧，RemoteDesktop 设备授权与键鼠还需 GNOME/KDE 实测 |
| 协议 v2 能力交换框架 | **默认生效（框架） / 待接入（单项能力）** | `quic.offer`/`quic.answer` 已交换能力字段，目前 `PerFrameQUIC` 已消费协商结果，其余能力随对应阶段逐项接入 |
| QUIC 每帧独立 Stream + 超时 `CancelWrite` | **实验可用** | 已接通双端能力协商（`PerFrameQUIC`）；需在 host 侧设置 `XDESK_QUIC_PER_FRAME=1` 开启，旧接收端自动回退 GOP 流 |
| 双轨建连选轨与防抖降级 | **规划中** | 先用弱网实测数据确定选轨与重连阈值，现有三级传输与中继升级逻辑保持生效 |
| Reed-Solomon 视频 FEC | **规划中** | 待不可靠视频通道确定后验证恢复收益和额外带宽 |
| 进程内 LGPL `libavcodec`（`xdesk_media`） | **实验可用 / 待实机验证** | 常规 Windows 64 位和 Linux CGO Host 在安装对应媒体库后可通过 `XDESK_MEDIA_D3D11=1`、`XDESK_MEDIA_X11=1` 或 `XDESK_MEDIA_WAYLAND=1` 开启，硬件编码待逐设备验收 |
| Cisco OpenH264 按需下载与离线镜像 | **规划中** | 生产接入需完成各平台发行物来源和完整性验证 |
| 跨平台弱网矩阵实测 & VMAF 画质实机回归 | **待实机验证** | `scripts/stream-baseline.sh` 与 `scripts/vmaf-baseline.sh` 已备好，按[双设备验收矩阵](stream-performance.md#双设备验收矩阵)在目标设备上执行 |

### 本机组件对比

Apple M1 Pro 上，以下数据取三次测量的中位数。

| 测量项 | 原路径 | 新路径 |
| --- | --- | --- |
| 回环 WS 单条 64 KiB 消息接收 | 73.2 µs，138,193 B 分配，19 次分配 | 45.7 µs，118 B 分配，3 次分配 |
| SQLite 会话存在性查询，8 个并发执行者 | 9.43 µs/op | 6.42 µs/op |
| PCM 环形缓冲写入并读回 1,920 个样本 | 14.1 µs | 0.14 µs |
| Chromium 校验 64 MiB 文件期间的主线程计时器最长间隔 | 约 472 ms | 约 5.6 ms |
| 同一 Chromium 文件的 SHA-256 总耗时 | 约 471 ms | 约 550 ms |
| Chromium 编码一块 384 KiB 数据为 Base64 | 7.53 ms | 0.026 ms |

WS 测试使用同一 Gorilla 回环连接比较读消息方式。SQLite 对比使用同一磁盘数据库和同一条查询，测试期间只有读操作。Web 校验测试使用相同的哈希实现比较主线程和 Worker。Base64 测试比较旧的字符串转换和浏览器原生字节数组编码，桌面二进制 IPC 可直接传原始 384 KiB 数据。串流端到端延迟、音频播放延迟和文件实际传输吞吐仍需双机测试。

Linux 的 RandR 查询和 Portal 建连有独立对比，见 [Linux 显示与 Portal 基准](stream-performance.md#linux-显示与-portal-基准)。

---

## 风险与对策

| 风险 | 对策 |
| --- | --- |
| Go 接入多家原生 SDK（CGO、动态加载、驱动崩溃） | 统一接口 + 崩溃自动回退；NVENC 先行验证 |
| 硬件对 intra refresh / RFI / LTR 支持不一致 | 能力探测 + 白名单，不支持时回退 IDR |
| 低延迟参数拖低画质 | VMAF 基线 + CI 回归，超出阈值阻断合并 |
| 双轨切换影响兼容性与维护成本 | 协议版本 + 能力协商；两套传输栈共用基线矩阵与测试规范 |
| 4:4:4 在部分设备回退软解导致延迟上升 | 以解码端明确上报硬解为准，文本场景可选 |
| 人力紧张导致战线拉长 | 平台串行推进，按一期/二期验收线交付 |
| 开源许可与双许可合规 | 商业化前请法务终审；双许可前补齐 CLA |
| OpenH264 官方源不可达 | 支持配置离线镜像并验证固定摘要，失败时提示用户选择硬件编码 |

## 阶段划分与里程碑

- **一期验收线（1–2 人亦可交付）**：M1 + M2 + M3（优先覆盖约 80% 用户的核心痛点）。
- **二期**：AMF / oneVPL、Linux 全链路原生化、编码端旧路径与 FFmpeg 打包流程清理。
- **工期参考**：按 3–4 名专职音视频工程师估算约 24–28 周；1–2 人约需 1 年。

| 里程碑 | 周期 | 交付内容 |
| --- | --- | --- |
| **M1** | 第 1–4 周 | 阶段 0 基线上线；GOP 与码控参数修复；拥塞检测改进 |
| **M2** | 第 5–9 周 | 双轨传输与建连选轨落地；协议能力协商；Windows NVENC 原型 |
| **M3** | 第 10–16 周 | Windows NVENC 完整版与恢复机制；macOS 补齐；Linux 启动 |
| **M4** | 第 17–22 周 | AMF/oneVPL；Linux 原生管线；Web/Android 适配；解码渲染缺口修复 |
| **M5** | 第 23–28 周 | 灰度放量，达标后删除编码端旧路径与 FFmpeg 打包流程 |

每个里程碑末尾使用阶段 0 基准矩阵复测，输出延迟、卡顿与画质三项对比。

## 待定项

1. **内网/离线环境的 OpenH264 下载策略**：确定离线镜像的默认配置与管理员指引。
2. **团队人数与各平台负责人**：确认一期/二期具体排期。
3. **目标 GPU 与驱动最低版本**：确认 RFI / LTR / intra refresh 的支持范围。
