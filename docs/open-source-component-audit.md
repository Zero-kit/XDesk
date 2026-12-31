# XDesk 手写实现与开源组件复核

复核基线为 `1373ccc7` 加当前工作区改动。范围覆盖 Go 服务端、Host、Viewer、C/Objective-C 媒体层、Tauri、Web、Android、部署及发布工具。前半部分记录初审建议，后续改动和实测见[审计后的实现状态](#审计后的实现状态)、[第二轮选型复核](#第二轮选型复核)、[本轮实施与回归](#本轮实施与回归)和[外围组件增补复核](#外围组件增补复核)。

## 先做什么

| 优先级 | 调整 | 依据与验收 |
| --- | --- | --- |
| 1 | 核对 Android 非阻塞音频短写并补齐播放指标 | 现有 AudioTrack 已启用低延迟。先量短写、空写和 underrun，再用有线和蓝牙真机比较 AudioTrack 与 Oboe 并检查 PCM 桥拷贝。改动同时可能影响声音连贯性 |
| 1 | Web 文件上传按受限批次调度 | 实际文件工具走 WebSocket。先在现有协议上比较批量让出、队列上限及显式限速。Chromium 回环中，约 1.14 s 降到 0.39 s。上线条件包括同窗口操作延迟、断点续传、取消及弱网 |
| 1 | Linux 原生采集和显示实际路径先打点 | 区分 FFmpeg x11grab 的 SHM、进程内 GetImage、libyuv 实际符号命中、EGL DMA-BUF 及 CPU 回退。随后比较采集与渲染的 CPU、帧时 P95、丢帧和画质 |
| 2 | Steam VDF/ACF 解析换上游库 | 目前按行和引号提取。候选 `steamlocate` 或只替换解析用 `keyvalues-serde`。收益主要是格式兼容及少维护一套扫描，保留 Flatpak 和多安装路径行为 |
| 2 | 统一桌面 Host 与 Android 投屏的 Opus 分帧 | 两端已采用 Pion Opus。独立的 PCM 分帧可共用，保留静音、掉帧和多接收端策略。更换编解码器依赖看 CPU profile 和音质对照 |
| 2 | 收紧设备查询与心跳写入 | 设备查询已迁入 WAL 只读池，稳定心跳合并写入。下一步量测并发读写时的等待和吞吐 |

## 本机速度对照

| 工作负载 | A | B | 可得出的结论 |
| --- | ---: | ---: | --- |
| Chromium 145 + 本机 Gorilla，12 MiB 上传，32 KiB 块 | 每块让出一次 1,137.1 ms | 每四块让出一次 391.8 ms | B 约 2.9 倍快。三轮中位数，收端验块大小、序号字节及总长度，峰值浏览器缓冲均为 32 KiB。测试含浏览器与 WS 传输，缺少线上 Host 的授权、写盘、复传及共享中继并发 |
| SQLite 同一查询方案，设备查询索引前后 | 162 µs | 51.6 µs | 同驱动先拿到约 3.14 倍。2,010 条设备数据中读取十条 |
| SQLite 同一磁盘 WAL 表、索引和 SQL，现代 Go 驱动 vs CGo 驱动 | modernc 设备列表 53.39 µs、更新 19.76 µs | mattn 25.92 µs、14.85 µs | B 的操作分别省约 27.5 和 4.9 µs，包含两个驱动内置 SQLite 版本差异。M1 Pro、顺序运行三轮。Docker 与 Go 服务端分发采用 CGO=0 |
| 同一个合成 SDP offer，确定编码种类 | 手写行扫描 3.95 µs、13 次分配 | Pion 完整解析 12.31 µs、44 次分配 | A 局部耗时更低。B 的收益是按媒体段解释并更易保留 SDP 语义，两条路径均是建连时执行 |
| Gorilla 回环，64 KiB 消息 | 旧读取 73.2 µs、约 138 KB 分配 | 已接入的缓冲复用 45.7 µs、118 B 分配 | 在原库上优化后局部读取更快 |
| Chromium 64 MiB 文件校验 | 主线程最长计时器间隔约 472 ms、校验 471 ms | Worker 约 5.6 ms、校验 550 ms | Worker 改善主线程响应，校验总耗时增加 |
| Alpine ARM64 虚拟机，X11 探测与 Wayland Portal 建连 | xrandr 1.33 ms、Python/Gio 173 ms | xgb/randr 0.23 ms、godbus 21 ms | 既有方案减少进程或 IPC 开销。分别测到活动输出与授权流信息 |
| M1 Pro 上的合成 1080p 转色内核 | 标量 Host 2.51 ms、Viewer 3.25 ms | libyuv 0.44 ms、0.45 ms | SIMD 路径在局部测试更快。Viewer RGB 最大差异 13 LSB，仍需 Linux 包版本、画质和完整路径对照 |

本轮新增回环与隔离对照使用 Apple M1 Pro。WS 调度方案对照中，两边读取同一大小的 Blob、采用相同的 128 KiB 高水位及 15 ms 拥塞轮询，差异为默认 2 ms 让出频率，耗时从首块读取到收端确认。SQLite 使用同一 15 列、每次返回十条的列表查询。SDP 使用同一个 Pion 音视频 offer。已接入项目的详细测量见 [串流优化记录](stream-optimization-plan.md#本机组件对比)与 [Linux 显示与 Portal 基准](stream-performance.md#linux-显示与-portal-基准)。

## Host、Viewer 与跨平台媒体

| 当前代码 | 可复用方案 | 判断 |
| --- | --- | --- |
| [X11 实验采集](../server/internal/hostagent/capture/media_linux.go#L157)每帧走普通 GetImage，[默认采集](../server/internal/hostagent/encode/ffmpeg_input_linux.go#L58)调用 FFmpeg x11grab | xgb/shm 或进程内 libavdevice。FFmpeg xcbgrab 在构建和服务器支持 SHM 时已走共享内存 | 以真实默认路径为基线。用同一编码器和分辨率比较采集及转色，单独记录 X11 往返与复制。 [FFmpeg xcbgrab 源码](https://ffmpeg.org/doxygen/8.1/xcbgrab_8c_source.html#l00468) |
| [Linux 转色](../server/internal/mediaconvert/libyuv_linux.h)有实验 libyuv，系统库缺新符号时自动回退 | libyuv。先报告 Host 和 Viewer 各自的实际启用状态 | 只检查 `libyuv.so.0` 存在会把回退误当成实验结果。Host 使用较新的矩阵接口，Viewer 的矩阵和色彩边界需要回归。 [libyuv 接口变更](https://chromium.googlesource.com/libyuv/libyuv/+/f69a479f04628880917aad773faba32753811a6d) |
| [Linux Viewer EGL 导入](../server/internal/viewer/ui_linux.c#L674)已支持 EGL fence 异步回收与 CPU 上传回退 | EGL fence 与导入资源生命周期管理，色彩和着色器可评估 libplacebo | 对照同步回收，测 GPU 等待及拷贝次数。引入完整渲染库需要验证 VAAPI、DMABUF modifier 和 SDL 生命周期。 [libplacebo](https://libplacebo.org/renderer/) |
| [Linux Host 音频](../server/internal/hostagent/audio.go#L44)通过 pactl、parecord 或 FFmpeg 管道 | `libpulse` 的 monitor 流，或 PipeWire `pw_stream` | 可减少外部进程并收集缓冲及设备事件。需要确认默认输出切换、虚拟 sink、CPU、尾延迟及欠载。 [PulseAudio](https://www.freedesktop.org/software/pulseaudio/doxygen/streams.html) · [PipeWire](https://pipewire.pages.freedesktop.org/pipewire/page_streams.html) |
| [Host Opus 分帧](../server/internal/hostagent/audio/packetizer.go#L21)与 [Android 投屏音频](../server/pkg/mobilecore/screen_host_media.go#L288)分别组 20 ms PCM 并配置同类 Opus 编码 | 共用已引入的 Pion 音频分帧和配置。Xiph libopus 作为编码 CPU 明确占热时的对照 | 静音抑制和多接收端队列由各端保留。更换库需要对比相同采样率、码率、质量和帧长。 [Xiph Opus](https://github.com/xiph/opus) |
| [Wayland 授权](../server/internal/hostagent/capture_linux_wayland.go#L247)支持 Python/Gio 和实验 godbus，另有 GStreamer 控制辅助进程 | godbus 继续做 GNOME/KDE 对照。GStreamer C API/appsink 可评估是否合并控制与采集 | 当前辅助进程控制的是原生 GStreamer。变更需验授权取消、同一源重开、重调码率和低活动桌面最后一帧。 [Wayland 验收](v0.6.4-acceptance.md#12-月-31-日-linux-显示与-portal-验收) |
| [X11 隐私恢复](../server/internal/hostagent/privacy/display_linux.go#L53)原来只解析亮度，现已切换完整曲线。另有 [Tauri 虚拟输出](../client/src-tauri/src/virtual_display.rs#L166)解析 xrandr | Go RandR gamma LUT 读写及完整恢复记录，Tauri 用 Rust RandR 绑定 | 这是两处与上轮 Host 活动输出不同的入口。隐私路径需验证独立恢复进程、故障回滚和热插拔，维持旧恢复记录可读 |
| [Linux 剪贴板文本与键入](../server/internal/hostagent/os_other.go#L26)依赖 CLI，[图片](../server/internal/linuxclipboard/image.go#L21)有另一套 CLI 封装，[X11 文件剪贴板](../server/internal/fileclipboard/clipboard_linux.c#L20)单独管理 selection | X11 可在现有 xgb/XCB 上共用所有权与 MIME 管理。Wayland 的 Rust 端可评估 wl-clipboard-rs 支持范围 | 鼠标与普通键码已有 [XTEST](../server/internal/hostagent/cursor_linux.go#L84)。Unicode 键入、剪贴板所有权、INCR 大数据及不同 compositor 的权限分别测，库的兼容范围决定能否减少子进程。 [wl-clipboard-rs](https://github.com/YaLTeR/wl-clipboard-rs) |
| macOS ScreenCaptureKit/CoreAudio/VideoToolbox、Windows DXGI/MFT/WASAPI、Linux FFmpeg/SDL2 | 继续用现有平台 API。统一回归接口比统一后端更直接 | 设备权限、Windows 服务会话、GPU 表面和输入释放属于接入行为。改用通用框架后仍需验证这些行为。 [已有管线](stream-optimization-plan.md) |

## Go 服务端、连接与数据

| 当前代码 | 可复用方案 | 判断 |
| --- | --- | --- |
| [WS 中继](../server/internal/relay/ws_relay.go#L56)使用 Gorilla，含缓冲池和分层队列 | Gorilla 继续作基线。gobwas/ws 或 coder/websocket 仅在 WS 层 profile 成为主要开销时参测 | 当前内存收益已经来自生命周期与池化。独立复测已排队 32 KiB 的有序转交约 52 ns、零分配，这项只覆盖队列 |
| [信令](../server/internal/signaling/quic_resume.go)及[视频队列](../server/internal/stream/relay_video.go)维护会话接管、显示恢复、关键帧及批次淘汰 | QUIC 已用 quic-go，WebRTC 已用 Pion。GStreamer 或常规消息队列仅能替换其中独立层 | 保留现有恢复协议。比较替代时需覆盖静止桌面、过期帧、键鼠状态和切线 |
| [WebRTC pacing](../server/internal/hostagent/transport_webrtc.go#L88)已用 Pion GCC 估带宽，[XDesk 队列](../server/internal/hostagent/rtc_pacer.go#L29)负责帧级时效 | 单独比较 Pion LeakyBucketPacer 与当前发包节奏 | 保留分配 RTP 序号前的帧淘汰。比较动态码率同步、P95 排队和丢包恢复，测试只启用一种包级 pacer。 [Pion GCC](https://pkg.go.dev/github.com/pion/interceptor/pkg/gcc) |
| [手写 SDP 编解码器选择](../server/internal/hostagent/transport_webrtc.go#L27)有附属的字符串解析 | 已通过 Pion 引入的 SDP 解析器 | 完整解析局部更慢，成本约多 8 µs。建议从媒体分段正确性、不同端重复解析出发评估。 [Pion SDP](https://pkg.go.dev/github.com/pion/sdp/v3) |
| [端口转发](../server/internal/portforward/mux.go#L307)有自己的 WS 复用，QUIC 路径用[现成流](../server/internal/portforward/quic.go#L59) | Yamux/smux 可作为有序 TCP 字节流的协议候选 | UDP 数据报、流量额度、半关闭和跨版本要单独适配。没有现网数据证明替换吞吐更快。 [Yamux](https://github.com/hashicorp/yamux) |
| [SQLite](../server/internal/store/sqlite.go#L109)磁盘 WAL 写串行，部分查询已走只读池。[设备查询](../server/internal/store/sqlite.go#L401)与[心跳写](../server/internal/signaling/hub.go#L638)仍有优化空间 | 保留 modernc 作为纯 Go 基线。mattn 仅作允许 CGO 的对照。sqlc 可减少重复映射 | 单次查询的微秒收益尚不能外推到远控延迟。控制面有规模压力时优先测读池、索引和写入频率。 [mattn/go-sqlite3](https://github.com/mattn/go-sqlite3) |
| [嵌入式 TURN](../server/internal/relay/turn.go)已用 Pion TURN，支持配置[外置 TURN](../server/cmd/xdesk-server/ice_service.go#L142) | 多实例或专用中继可对比 coturn | 同条件测真实中继吞吐、P95、PPS、CPU 与部署复杂度。现有部署模型适合继续作为轻量基线。 [coturn](https://github.com/coturn/coturn) |

## Web、桌面壳与 Android

| 当前代码 | 可复用方案 | 判断 |
| --- | --- | --- |
| [Web 上传](../web/src/lib/transfers.ts#L305)每 32 KiB 默认让出 2 ms，高水位时每 15 ms 检查缓冲。[实际入口](../web/src/hooks/useHeadlessSession.ts#L238)是 WebSocket | 采用浏览器 WebSocket 背压读数与小批量时间预算。若以后采用 DataChannel，再接入低水位事件 | 回环已有调度差异证据。文件与输入共存时应同时看吞吐和交互尾延迟。 [WebSocket bufferedAmount](https://developer.mozilla.org/en-US/docs/Web/API/WebSocket/bufferedAmount) · [DataChannel bufferedamountlow](https://developer.mozilla.org/en-US/docs/Web/API/RTCDataChannel/bufferedamountlow_event) |
| [Web 音频解码输出](../web/src/lib/wsRelayAudio.ts#L102)在主线程拆声道并转交 Worklet，[Worklet](../web/public/relay-audio.js#L15)自己处理环形缓冲 | WebCodecs Dedicated Worker + transferable 缓冲，再按数据评估共享内存或其队列库 | 浏览器已有原生解码。先量主线程占用、Worklet 欠载和慢速设备，优先改线程和缓冲。SharedArrayBuffer 需核对跨源隔离及桌面 WebView。 [AudioDecoder](https://developer.mozilla.org/en-US/docs/Web/API/AudioDecoder) · [共享内存要求](https://developer.mozilla.org/en-US/docs/Web/JavaScript/Reference/Global_Objects/SharedArrayBuffer) |
| Web 视频已有 [WebCodecs](../web/src/lib/wsRelayVideo.ts#L135)、Worker 与 WebGL，文件夹已有 [fflate](../web/src/lib/folderArchive.ts#L76)，终端已有 [xterm.js](../web/src/components/headless/TerminalPanel.tsx#L64)，文件列表已有 [TanStack Virtual](../web/src/components/headless/FileBrowserPanel.tsx#L87) | 维持这些基础能力，按瓶颈调整使用方式 | 视频可评估纹理复用，但尺寸变化、掉线恢复和 WebView 兼容需保留。引入播放器框架的收益应按相同低延迟协议验证 |
| 桌面 [Steam 扫描](../client/src-tauri/src/launcher.rs#L164)与[打开链接、定位文件](../client/src-tauri/src/system_ops.rs#L197) | `steamlocate` 代替手写 VDF/ACF 扫描。Tauri Opener 代替部分 OS glue | Steam 保留 Flatpak、多个库及坏清单跳过。Opener 保留文件授权、链接白名单、Windows UNC 行为，性能不是这两项的主要验收指标。 [steamlocate](https://docs.rs/steamlocate/latest/steamlocate/struct.SteamDir.html) · [Tauri Opener](https://tauri.app/plugin/opener/) |
| 桌面 [Host 会话状态](../client/src-tauri/src/host_sessions.rs#L285)后台每 0.75 s 或 1.75 s 轮询 | 托盘计数和浮窗列表已去重，后续可对照 Host 事件或长轮询 | 后台调度已处理原来的主线程读盘问题。需测空闲唤醒，事件方案需保留 Host 服务重启后的重连 |
| Android [AudioTrack](../mobile/android/app/src/main/java/com/xdesk/mobile/stream/LowLatencyAudioPlayer.kt#L56)低延迟输出，非阻塞写仅专门处理设备失效 | 监控短写、空写、underrun，然后对比 Oboe/AAudio | 缓冲容量下限约等于 40 ms 的 PCM 样本量。端到端延迟由实际排队和设备共同决定。留在同一个 JNI 推送路径时，换输出库仍会保留 PCM 拷贝。 [AudioTrack](https://developer.android.com/reference/android/media/AudioTrack) · [Oboe](https://developer.android.com/games/sdk/oboe/low-latency-audio) |
| Android [MediaCodec](../mobile/android/app/src/main/java/com/xdesk/mobile/stream/HardwareVideoDecoder.kt#L222)同步轮询，提交 Surface 后记录呈现 | 比较 MediaCodec.Callback 和现有低延迟队列，单独记录 Surface 回调时间 | Media3 还会经过 MediaCodec。评估 CPU、帧间抖动、AV1 回退与路由切换。Surface 回调属于诊断数据，物理出画需另测。 [MediaCodec 回调](https://developer.android.com/reference/android/media/MediaCodec.OnFrameRenderedListener) · [Media3](https://developer.android.com/reference/androidx/media3/exoplayer/mediacodec/SynchronousMediaCodecAdapter) |
| Android [设备列表](../mobile/android/app/src/main/java/com/xdesk/mobile/data/XDeskApi.kt#L445)先解析 JSON 树再手映射。[会话配置](../mobile/android/app/src/main/java/com/xdesk/mobile/data/PrefsStore.kt#L43)同时涉及设备、账号和密钥库 | 稳定接口先复用已有 kotlinx.serialization 的 DTO。普通设置可以评估 Jetpack DataStore | DTO 验证旧 Host 缺省字段和未知字段。迁移设置需保留既有账号隔离及储存兼容，启动耗时和内存单独测量。 [Kotlin JSON](https://kotlinlang.org/api/kotlinx.serialization/kotlinx-serialization-json/kotlinx.serialization.json/-json/) · [DataStore](https://developer.android.com/topic/libraries/architecture/datastore) |
| Android [更新下载](../mobile/android/app/src/main/java/com/xdesk/mobile/data/AppUpdater.kt#L301)在 IO 线程封装进度和校验 | 复用已经引入的 OkHttp 取消和 Okio 流处理 | 保留重定向约束、磁盘临时文件和验证后提交。Downloader 框架的首要收益是取消与维护，尚无吞吐对照 |

## 构建、部署与整机竞品

- 版本比较已经复用 Go x/mod、Rust semver、Web node-semver 和 Python semver。Web 留有长数字预发布号的精确比较，发布仓库状态、构建号单调性与资产清单是各库之上的项目规则。ZIP 已采用 Go 标准库和 fflate，ZIP 额度、路径规则、文件变更及续传仍需上层处理。 [发布元数据](../scripts/release_metadata.py) · [Web 版本兼容](../web/src/lib/semver.ts) · [Host ZIP](../server/internal/hostagent/filetransfer/file_browser.go#L139)
- GitHub Actions 已复用 checkout、语言环境、Docker Buildx/build-push 和仓内复合步骤。维护工具已用 Docker Compose 和 Python sqlite3。跨端一致性、增量回退和资产晋升适合继续共享步骤并测 CI 耗时，不应归因到运行时串流速度。 [服务端打包](../.github/workflows/release-server.yml) · [维护工具](../scripts/xdesk-maintenance.py)
- 整机对照以 Sunshine + Moonlight 对游戏串流，以 RustDesk 对远控与中继。应固定设备、网络模式、分辨率、刷新率、编码、码率和硬件路径，测输入到显示 P50/P95、卡顿、长稳和重连。此轮组件数据不足以排名整机。 [Sunshine](https://sunshine.lizardbyte.dev/) · [RustDesk](https://github.com/rustdesk/rustdesk) · [双设备验收](stream-performance.md#双设备验收矩阵)

审计时复跑了 Web 139 项测试和 Go 中继、信令、存储测试，均通过。文档中的本地对照只覆盖列出的负载。

## 补查的三个局部热点

| 当前代码 | 候选与验证条件 |
| --- | --- |
| [Windows Viewer 异步 MFT](../server/internal/viewer/decode_windows.go#L518)用非阻塞 GetEvent 探测事件，等待期间每 1 ms 重新检查 | 仍用 Media Foundation，比较 BeginGetEvent/EndGetEvent 回调唤醒。采样输出就绪到提交的 P95、唤醒次数和切换分辨率失败率，保留设备丢失和退出逻辑。 [Microsoft 异步 MFT](https://learn.microsoft.com/en-us/windows/win32/medfound/asynchronous-mfts) |
| [macOS Core Audio Tap](../server/internal/hostagent/audio_tap_darwin.m#L214)已经用系统 AudioConverter 重采样，消费线程在空队列时每 4 ms 醒来 | 对照等待通知与当前轮询，测空闲唤醒及写入缓冲到消费的 P95。实时采集回调继续保持有界，验证欠载、切设备和退出清理 |
| [Host 目录下载](../server/internal/hostagent/filetransfer/file_browser.go#L173)所有普通文件用 Deflate，[Web 目录上传](../web/src/lib/folderArchive.ts#L95)使用存储模式 | 用 Go 标准 ZIP 的 Store/Deflate 按内容类型对照。局域网大安装包和弱网文本文件的目标不同，需同时量打包时间、实际传输字节和总耗时。 [Go archive/zip](https://pkg.go.dev/archive/zip) |

Apple M1 Pro 连续五轮，取单个 16 MiB 文件写入内存计数器的中位数。伪随机数据采用默认 Deflate 为 3.71 ms，Store 为 2.13 ms，两份 ZIP 均约 16 MiB。重复日志采用默认 Deflate 为 5.48 ms、约 56 KiB，Store 为 2.02 ms、约 16 MiB。本次样本用于说明压缩率和 CPU 的取舍，真实目录、磁盘和网络需要另测。

## 审计后的实现状态

| 调整 | 当前状态 |
| --- | --- |
| Windows MFT 回调 | `XDESK_MFT_EVENT_WAKE=1` 开启。回调获取 Media Foundation 事件并通知原渲染线程，初始化订阅失败时回退轮询。Viewer 和事件队列回归测试已交叉编译，Windows GPU 实机仍待验证 |
| macOS Core Audio Tap 唤醒 | `XDESK_COREAUDIO_TAP_WAKE=1` 开启。队列生产者只在消费线程已准备休眠时发出通知。PCM 夹具覆盖两种路径和停车后唤醒、退出，实际设备的音频欠载与线程唤醒待测 |
| Host ZIP | 后缀和文件签名均匹配的常见压缩文件使用 Store，其他内容保持 Deflate。Store 导致总大小超限时重做 Deflate。覆盖错后缀、打包上限和临时文件清理 |
| Web 上传与 Android PCM | 不限速上传每四块让出一次，继续检查缓冲上限。AudioTrack 短写保留一段尾部，下一包到达时再试一次，积压有上限并记录短写、零写和 underrun |
| Steam 与 SQLite | VDF/ACF 改用 `keyvalues-parser`，旧式和新式库清单均有回归。设备列表和设备查询走已有 WAL 只读池，测试验证写事务未提交时仍可读到旧快照 |
| Linux Viewer DMA-BUF | 支持 `EGL_KHR_fence_sync` 的驱动在旧纹理后插入 fence，解码表面和纹理保留到 GPU 完成，最多保留四组。队列满、驱动缺少扩展、等待失败和退出时使用同步回收。用 `XDESK_LINUX_DMABUF_FENCE=0` 对照，采集渲染线程 CPU、帧时 P95 和丢帧。 [EGL_KHR_fence_sync](https://github.com/KhronosGroup/EGL-Registry/blob/main/extensions/KHR/EGL_KHR_fence_sync.txt) |
| 桌面 Host 会话 | 保持现有的 0.75 s / 1.75 s 查询间隔。无活动会话时停止读提醒配置，托盘与窗口回到空闲后停止向 UI 线程提交重复更新。Host 重启和旧版 loopback 接口沿用原有发现机制。 |
| 服务端 Host 心跳 | 复用 SQLite 条件更新，设备报告变化时立即提交，相同报告每分钟更新一次 `last_seen_at`，断线时补记最后一次实际心跳，每条心跳仍参与实时指标和在线状态处理。固定 20 s 心跳且报告稳定时，设备行更新由每分钟三次变为一次，SQLite 仍执行条件语句。并发负载下的写锁等待和实际吞吐待测。 |

## 12 月 31 日组件性能和功能复查

Apple M1 Pro，浏览器为 Chromium 145。下表列出组件耗时，文件列表不含磁盘枚举、网络和绘制，音频不含实际播放设备。基准用临时夹具，仓库保留功能回归。

| 组件和负载 | 原实现 | 已采用 | 功能对照与取舍 |
| --- | ---: | ---: | --- |
| Web 文件列表，5,000 条混合中英文名与编号，7 轮中位 | 112.4 ms | 9.0 ms | 复用 Intl.Collator，目录优先与数字顺序一致 |
| Go Host，10,000 条文件名含中文和大写 JPG，每 11 条一个目录，3 轮中位 | 16.83 ms | 1.94 ms | 预计算小写键，按目录、折叠名、原名排序。分配从 5.10 MB 降至 0.404 MB |
| 浏览器兼容分支，65,538 字节 Base64 解码，9 轮中位 | 2.705 ms | 0.125 ms | 复用 atob 后写入定长数组。原生 API 0.020 ms。Chromium 屏蔽原生 API 模拟旧环境，16 组输入校验一致 |
| Web 音频，960 帧双声道写入及 128 帧分块读取，9 轮中位 | 42.11 µs | 3.28 µs | 连续写入使用 Float32Array.set，保留回绕、短右声道、预缓冲和丢积压逻辑。1,500 组输入比较通过。OfflineAudioContext 48 kHz 每声道 48,000 个样本逐值一致，其中 41,280 个非零 |
| macOS 交错双声道 Float 转 PCM16，每块 480 帧，9 轮中位 | 633.0 ns | 93.3 ns | ARM NEON 与原循环对照 613,800 个采样一致，尾部及其他架构采用标量。单声道与分离声道的 Accelerate 方案在单独对照中慢于原循环 |
| Windows 剪贴板 1920×1080 32 位 BI_RGB 解包，Mac 上 5 轮中位 | 3.52 ms | 2.10 ms | Go 每次转换两个像素。覆盖奇数宽、上下行序、保留字节强制不透明。Windows amd64 测试程序已交叉编译，原机待测 |

### 候选库的限制

- base64-js 1.5.1 接受部分非法字符，部分缺少填充或含空白的合法输入也与 atob 结果不同。配对消息统一走已有编解码模块。
- ringbuf.js 0.4.0 在跨源隔离页面的双队列读写为 2.58 µs，使用 SharedArrayBuffer。该对照仅含稳定读写，缺少现有欠载和积压策略。跨线程传输与真实音频欠载待测。
- libyuv 的 ARGBToABGR 加不透明处理为 1.17 ms，仅覆盖固定尺寸转换和分配。Windows 原机、库分发和其他 DIB 格式仍需验证。
- Android 设备列表在本机 JVM 上对照 kotlinx.serialization 1.9.0 可空强类型 DTO。10 台设备中位数 18.9 → 12.6 µs，200 台 391.7 → 245.8 µs。缺省字段、未知字段、空值与越界指标样本一致，混入数字名称和非法刷新率的旧数据会导致整批解析失败。保留现有逐字段容错。无已连接 Android 设备，Oboe 播放和蓝牙欠载待测。

### Linux 手写组件补测

Alpine ARM64 虚拟机，临时夹具。三项均保留当前路径。

| 对照 | 现有实现 | 候选 | 结论 |
| --- | --- | --- | --- |
| 输出监听，默认共享内存设置 | parecord 首块中位 19.30 ms，块间隔 P95 24.37 ms | libpulse-simple 首块 16.87 ms，P95 25.43 ms | 首块更快，尾部间隔偏大。PulseAudio 日志出现 memfd 传输回退 |
| 客户端禁用共享内存重测 | 首块 17.40 ms，P95 25.02 ms | 首块 18.56 ms，P95 24.66 ms | 排名反转，缺少稳定优势 |
| HUD 单行英文数字，5 轮中位 | 位图 5.38 µs | SDL2_ttf 2.24.0 + DejaVu Sans 11，混合渲染并贴图 10.83 µs | 测试字体缺少「性」，字形和尺寸不同。未比较缓存整行纹理 |
| 读取截图桌面目录，3 轮中位 | 每次解析及检查 4.36 µs | adrg/xdg v0.5.3 全量 Reload 加检查 10.33 µs，缓存加检查 0.54 µs | 配置从「桌面一」切到「桌面二」时缓存仍指向旧目录。当前只在保存截图时查询 |

音频两条路径交替运行各 8 次，每次读取 30 个 20 ms 非零 PCM 块，48 kHz 双声道 S16LE。固定同一个 null sink 的输出监视源。首块从启动进程计时，未计默认设备查询和 Opus 编码。实体声卡切换、PipeWire 原生路径和长时间欠载仍待测。

虚拟机缺少 `/dev/dri`，无法对照 VAAPI 导入和 libplacebo 的真实 GPU 帧时。ADB 无在线设备，Android Oboe 的真机延迟和欠载仍待测。

## 配置、日志和并发复查

本轮清单共 10 项。下表的桌面诊断合并了日志读取与轮转两项，六行共覆盖七项，余下三项见下节。共 9 项调整生产代码，Host 启动重试保留原实现并补测试。本轮基准使用 Apple M1 Pro。除 Chromium 页面回归外，以下数据只覆盖各自的局部操作。

| 项目 | 实现与对照 | 验证边界 |
| --- | --- | --- |
| 端口转发设置 | fsnotify 监听父目录。连续 20 次原子替换配置，确认后立即进行下一次，确认耗时 P50 从 250.37 ms 降至 1.48 ms，P95 从 255.65 ms 降至 1.67 ms | 每 1 ms 检查确认文件，连续写入让旧方案接近完整轮询周期。禁用且确认成功后每 2 s 兜底，启用、监听不可用或确认失败时每 250 ms 兜底 |
| 审计日志 | 超过 80 条时用 TanStack Virtual。2,000 条模拟记录，Chromium 1200×720 首次挂载 20 行，400×720 挂载 12 行 | 桌面两轮，移动布局三轮。验证长详情展开、滚动至末尾、回顶、导出全部匹配记录和筛选。已加载数据仍驻留内存 |
| 桌面诊断 | memchr 反向定位换行。release 内存夹具取最近 60 行，七轮中位。普通日志 9.37 → 1.62 µs，CRLF 8.29 → 6.47 µs，超长单行 254.5 → 63.5 µs | 不含磁盘耗时。保留 256 KiB 读取上限。Host 和 Viewer 启动时共用 5 MiB 轮转及打开逻辑，同一桌面进程内串行执行。运行中的子进程仍可继续写入 |
| 光标缓存 | Host、原生 Viewer、Windows 句柄复用 HashiCorp golang-lru v2.0.7。对照旧版 Go Viewer，4 项轮换命中 26.45 → 16.30 ns，64 项 46.66 → 20.83 ns，三轮中位，两边命中均零分配 | Host 在消息入队成功后更新 64 项顺序。Windows 句柄独立限制为 32 个，淘汰和清空时释放。Windows 实机 GDI 资源待验 |
| ICE 并发请求 | 32 个等待者加入一次模拟请求，三轮中位。共享完成通道 7.73 µs、272 B、5 次分配，singleflight.DoChan v0.8.0 为 30.19 µs、约 5,889 B、75 次分配 | 只测等待和通知，不含 HTTP。保留共享通道，快照更新和通知在同一次加锁内完成，直接探测按需检查 STUN 地址。回环测试确认 32 个调用方加入同一请求 |
| 账号缓存 | 复用现有账号会话和版本机制。请求期间 10 次无版本刷新合并为一次补拉，相同快照跳过重复通知和本地写入 | 版本落后时退避重试，保留账号切换隔离、未确认修改和端口转发前的独立在线检查 |

### Web 光标、Host 重试与设备预览

| 项目 | 本机对照 | 决定及限制 |
| --- | --- | --- |
| Web 光标缓存 | Chromium 145 轮换命中 4 / 64 个键，原 Map 为 46.00 / 48.33 ns，lru-cache 11.6.8 为 20.67 / 27.67 ns，tiny-lru 13.1.1 为 19.67 / 25.33 ns。三者串流页 JS 的 gzip 大小依次为 59.50、66.78、60.80 kB | 采用 tiny-lru，维持 64 项，迟到的解码失败不会改变同名新项的淘汰顺序。预热后交替测 9 轮，每轮 30 万次，取中位数。命中测试不含图片解码、网络和绘制 |
| Host 启动重试 | 首次成功时原实现 3.73 ns、0 分配，backoff/v5 v5.0.3 为 91.23 ns、4 次分配。模拟 403 时分别为 57.05 ns、2 次分配和 205.7 ns、8 次分配 | 三轮中位，未计网络和休眠。库需关闭随机抖动和总时限，保留错误分类与取消处理。继续用现有循环，虚拟时钟覆盖持续 16 分钟以上的模拟故障，检查 1、2、4、8、16 秒后每 30 秒重试 |
| 服务端设备预览 | 512 个模拟在线设备各提交 256 KiB，调用 StorePreview 后执行 GC，Go 堆增量三轮中位从 128.03 MiB 降至 32.04 MiB | 复用 HashiCorp simplelru，每个 Hub 最多缓存 128 张已交付的预览，JPEG 载荷上限 32 MiB。采集完成后 20 秒主动清除，读取不续期。等待交付的图片和请求独立管理。超过容量后可能需要重新采集，数据不代表进程 RSS 或实际设备墙延迟 |

## 预览、分包和码流解析的补充对照

在 Apple M1 Pro、Go 1.27.4 上用临时模块隔离对照，复制当前工作区的缩放、分包、Annex B 和 SPS 函数，三轮取中位数。初测时未修改项目依赖或生产路径，缩图的后续选型见[光标、预览和 Web 编码复测](#光标预览和-web-编码复测)。下表不含采集、网络、硬解和显示耗时。

| 入口与样本 | 工作区 | 候选 | 结论 |
| --- | --- | --- | --- |
| [设备预览](../server/internal/hostagent/preview_common.go)，1920×1080 YCbCr 4:2:0 色块缩至 480×270，含质量 65 的 JPEG 编码 | 3.326 ms，129,611 次分配 | 已有的 [x/image/draw v0.23.0](https://pkg.go.dev/golang.org/x/image/draw#NearestNeighbor) 用 NearestNeighbor.Scale 和 Src，1.754 ms，11 次分配 | 初测色块 JPEG 相同，细纹样本有差异。补测小字与细线后选用 ApproxBiLinear。只覆盖 Linux 和 macOS 的 Go 回退路径，Windows 单独从 DIB 取样，macOS 优先用 sips |
| [HEVC 分包](../server/internal/hostagent/rtpsend/hevc.go)，单 NAL 正文 24 KiB，MTU 1188，21 包 | 3.279 µs，2 次分配 | [Pion RTP v1.10.6](https://pkg.go.dev/github.com/pion/rtp/codecs#H265Payloader) 开启 SkipAggregation，9.302 µs，55 次分配 | 保留现有实现。正文 64、1186、1187、24576、140000 字节时清空输入后，两边输出逐包相同。项目仍依赖 v1.8.11 |
| [HEVC SPS](../server/internal/stream/video_sps.go)，仓内 libx265 Main10 PQ 样本 | 482.9 ns，0 分配 | [mediacommon v2.11.0](https://pkg.go.dev/github.com/bluenviron/mediacommon/v2/pkg/codecs/h265#SPS.Unmarshal) 完整解析再检查关键信息，436.6 ns，6 次分配 | 单个完整样本都判为 HDR10。H.264 的最短 4:4:4 前缀在原测试中有效，候选完整解析报位数不足。适合作为完整样本的对照，不能直接替换前缀判断 |
| [Windows 剪贴板 PNG 编码](../server/internal/winclipboard/dib.go)，1080p 不透明 NRGBA，色块、渐变、混合细节 | 默认压缩依次为 19.64、44.27、57.75 ms | [标准库 BestSpeed](https://pkg.go.dev/image/png#CompressionLevel) 依次为 11.95、37.70、44.30 ms | 混合图从 193,544 B 增至 229,432 B。编码省 13.45 ms，按 10 Mbps 串行发送新增数据约需 28.7 ms。估算不含协议开销和流水重叠。保留默认值，避免更多图片越过 4 MiB 限制 |

## 光标、预览和 Web 编码复测

12 月 31 日，Apple M1 Pro，macOS Go 1.27.4 和 Alpine ARM64 虚拟机 Go 1.26.12。Go 临时基准各取三轮中位数。使用合成数据，不含屏幕采集、网络和呈现。三项改动均未新增项目依赖。

### 光标形状变化时的 PNG 编码

macOS、Windows、X11、Wayland 共用 [CursorImage.EncodePNG](../server/internal/hostagent/input/cursor_image.go)，通过标准库 `png.Encoder.BufferPool` 和 `sync.Pool` 复用压缩器，保留默认压缩。对照包含透明像素的 NRGBA 三角形，计 PNG 编码和 Base64，不计缓存查找与哈希。

| 环境与边长 | 每次新建 → 复用 | 每次分配字节数 |
| --- | --- | --- |
| macOS 32 px | 95.71 → 20.94 µs | 1,112,318 → 1,453 |
| macOS 64 px | 146.87 → 69.15 µs | 1,113,998 → 2,448 |
| macOS 128 px | 372.06 → 263.46 µs | 1,117,109 → 4,539 |
| Linux 虚拟机 32 px | 118.99 → 57.42 µs | 850,125 → 1,484 |

同一工具链下与默认编码逐字节比对。Windows、macOS 沿用像素哈希，Linux 沿用 PNG 哈希，热点仍参与缓存键。池可能在 GC 时释放，分配量不等同于常驻内存。光标位置移动且形状缓存命中时不会重新编码。

### 设备缩略图

[Go 缩图](../server/internal/hostagent/preview_common.go)采用已有的 `golang.org/x/image/draw.ApproxBiLinear`。输入为 1920×1080 合成图，上半部分为 basicfont 7×13 小字，下半部分为间距 17 和 23 像素的单像素竖线和横线。先按质量 90 编解码成 YCbCr 4:2:0，再计时缩至 480×270 并按质量 65 编码。误差为预览 JPEG 解码后亮度与输入每 4×4 区域平均亮度的均方根误差，越低越好。

| 方法 | macOS 耗时 | Linux 虚拟机耗时 | macOS 分配次数 | JPEG 字节 | 小字 / 细线误差 |
| --- | --- | --- | --- | --- | --- |
| 原逐像素取样 | 4.843 ms | 5.144 ms | 129,615 | 44,404 | 63.97 / 60.70 |
| NearestNeighbor | 3.216 ms | 3.346 ms | 15 | 44,183 | 60.70 / 60.02 |
| **ApproxBiLinear** | **4.591 ms** | **4.726 ms** | **15** | **39,999** | **32.47 / 34.40** |
| BiLinear | 25.197 ms | 24.473 ms | 20 | 28,940 | 15.04 / 13.99 |

最近邻最快。近似双线性在这个样本上兼顾细节、体积和耗时，仍可能漏掉细线。完整双线性每次分配约 16.5 MiB。macOS 另测 YCbCr 色块，4K 横屏从 3.319 降至 3.134 ms，1200×1920 竖屏从 9.463 降至 9.087 ms。1080p NRGBA 色块从 2.849 变为 2.870 ms，未见加速。改动覆盖 Linux 和 macOS 的 Go 回退，Windows DIB 与 macOS 首选 sips 路径未变。

### Web Base64 兼容编码

[编码入口](../web/src/lib/base64.ts)继续优先使用 `Uint8Array.toBase64()`。缺少该 API 时，每 8192 字节用 `Reflect.apply` 将子视图直接交给 `String.fromCharCode`，最后调用 `btoa`。临时对照 16 种非零偏移子视图，长度 0 至 1 MiB，含填充和分块边界，编码一致。交替顺序预热两轮，再测九轮取中位数，单位为每次编码的微秒。

| 运行环境与输入 | 展开运算符 | base64-js 1.5.1 | Reflect.apply | 原生 API |
| --- | --- | --- | --- | --- |
| Chromium 145，36 KiB | 740 | 389 | 116 | 4.4 |
| Chromium 145，64 KiB | 1,244 | 662 | 198 | 4.4 |
| macOS WKWebView，36 KiB | 450 | 283 | 67 | 3 |
| macOS WKWebView，64 KiB | 767 | 483 | 117 | 4 |

两种引擎均支持原生 API，兼容分支通过显式调用测量，WKWebView 另在子视图上屏蔽原生方法验证项目代码。未在旧版 WebView 真机复测。收益限于兼容分支的字节转换，不推算文件传输带宽。解码逻辑未改。

## 硬件试验与 dev 分发

本地构建可以直接测试。远端也可在包含待测代码的普通分支手动运行[桌面构建](../.github/workflows/build-client.yml)或 [Android 构建](../.github/workflows/build-android.yml)，下载 Actions 制品。工作区尚未推送的变更不会进入远端包。验证渠道升级、发布签名和安装回执时才需要对应渠道的发布制品。

| 场景 | 必要条件和对照 | 可推断的收益及边界 |
| --- | --- | --- |
| Windows 作 Viewer | 对同一异步硬解 MFT 比较 XDESK_MFT_EVENT_WAKE=0 和 1。核实 EventWake() 非空，记录 CPU、解码输出到呈现的 P95、丢帧和切换失败 | [异步事件](https://learn.microsoft.com/en-us/windows/win32/medfound/asynchronous-mfts)可减少等待时的 1 ms 轮询和空闲补查。同步解码器、订阅不可用时没有该收益。Windows 只作 Host 无法验证 Viewer 的回调 |
| Windows 作 Host | xdesk-gpu-check 强制原生路径，可本地测编码。实验 D3D11 需要另备[媒体库及依赖](../server/media/xdesk_media/README.md)，启动 Host 时设置 XDESK_MEDIA_D3D11=1 并核对实际编码后端 | [桌面打包脚本](../scripts/build-desktop.mjs)只额外复制 ffmpeg.exe，常规 dev 包不能单独验证 xdesk_media.dll |
| Linux 作 Viewer | 同一 VAAPI 设备先测默认路径，再开启 XDESK_LINUX_DMABUF=1，对照 XDESK_LINUX_DMABUF_FENCE=0 与 1。检查 VAAPI DMA-BUF import active、导入失败和 fence 回退，辅以 GPU 跟踪 | [DMA-BUF 导入](https://registry.khronos.org/EGL/extensions/EXT/EGL_EXT_image_dma_buf_import.txt)有机会减少 CPU 回读。[fence](https://registry.khronos.org/EGL/extensions/KHR/EGL_KHR_fence_sync.txt)可减少同步等待，但会延长部分表面的占用。没有真实导入或驱动不支持时不能外推 |
| Android 音频 | 现有 [AudioTrack](../mobile/android/app/src/main/java/com/xdesk/mobile/stream/LowLatencyAudioPlayer.kt) 已请求低延迟。先记短写、空写、丢弃量和 underrun。另做 [Oboe](https://developer.android.com/games/sdk/oboe/low-latency-audio) 回调后端后，在同机同路由比较扬声器、有线与蓝牙 | 7,680 B 对应 48 kHz 双声道 PCM16 的 40 ms 容量下限。不能据此认定实际排队 40 ms。若延迟主要来自蓝牙或上游排队，换库收益有限。当前 APK 不含 Oboe |

上述硬件收益均为待验证假设。测试时应保留实际后端、设备、驱动、分辨率和帧率，实验开关开启但发生回退的样本单独记录。

12 月 31 日已通过 XDesk 在 [Windows 测试机上运行离线测试](v0.6.4-acceptance.md#12-月-31-日-windows-原生-gpu-和呈现测试)。事件队列与修正测试初始化后的 NV12 呈现通过。[熄屏与亮屏对照](v0.6.4-acceptance.md#windows-熄屏与亮屏采集对照)复现了熄屏时 DXGI 无首帧、编码提交数为零。亮屏后 AMD 硬件 H.264 和 HEVC 各测 8 秒，分别输出 441 和 437 帧。建议保留原生 MFT，优先处理采集源无帧。仍缺真实硬解回调性能对照及可选媒体库的同条件测试。

### Windows AMD 原生与 FFmpeg 的取舍

[Windows 采集与硬件编解码对照](v0.6.4-acceptance.md#windows-采集与硬件编解码对照)补测了 H.264、HEVC 真实桌面采集和合成码流硬解。设备是旋转主屏，以下结论限定于本机及随附 FFmpeg 版本。

- **保留原生 DXGI、D3D11、MFT 主路径**。三轮中位 P95 包间隔为 18.9 / 17.9 ms。[FFmpeg 的 vpp_amf](https://ffmpeg.org/ffmpeg-filters.html#vpp_005famf) 接 AMD 编码器首包快 87 / 125 ms，但两者 P95 均为 25.1 ms。两条路径都不能承诺 GPU 内部零复制。
- **优先评估 AMD H.264 回退的 GPU 转色**。原始 BGRA 直送失败，强制 AMF 表面并转 NV12 后，DDA 与 WGC 均可出包。同尺寸重复帧对照中，较现有 [CPU 回读方案](../server/internal/hostagent/encode/ffmpeg_gpu.go) 节省 FFmpeg CPU 时间 95.4%，编码字节增加 9.7%。接入前核实色彩范围、动态画质、无重复帧启动及旧版本缺少滤镜时的回退。此机 `scale_d3d11` 创建纹理失败。
- **保留原生 Viewer 解码**。两轮各 240 帧均取得 GPU 纹理。FFmpeg 软件 H.264 解码吞吐高但占用更多 CPU。FFmpeg D3D11VA 命令行计时含启动，不能外推到进程内 libavcodec。该机使用同步 MFT，异步回调收益仍待有相应后端的机器验证。

## 第二轮选型复核

2026-12-31，Apple M1 Pro。以下为隔离实验和源码核对，未更改生产依赖、协议、数据库或安全策略。

### SQLite 账号快照

[GetAccountSnapshot](../server/internal/store/account_sync.go#L104) 在单写连接上开启只读事务。候选方案把整个只读事务移到[现有 WAL 读池](../server/internal/store/sqlite.go#L120)，所有子查询仍共用同一份快照。保留写事务和带 `RETURNING` 的写操作。当前版本与临时 Go overlay 版本均通过 `go test -count=1 ./internal/store`。

| 负载 | 当前单连接 P95 | 4 连接读池 P95 | 每秒快照数，当前 → 读池 |
| --- | ---: | ---: | ---: |
| 1 读 | 82 µs | 81 µs | 16,667 → 16,773 |
| 8 读 | 1,289 µs | 585 µs | 16,316 → 27,050 |
| 8 读 + 1 写 | 1,430 µs | 691 µs | 14,610 → 24,489 |

同一临时磁盘库，单账号、无偏好和规则，每组预热 10 次，读取 1,600 次并检查版本号。混合组同时单独执行 160 次用户行更新，吞吐按全部读写完成时间计算。交替顺序跑 5 轮，分别取吞吐和每轮 P95 的中位数。优先迁移这条只读事务，再验证多账号、大快照和写入尾延迟。单人低并发收益很小，不能据此推算串流 RTT。

### Web 上传准备

Chromium 145 无头模式，用合成 File 模拟[上传预校验](../web/src/lib/transfers.ts#L264)，每 384 KiB 异步读取一次。Worker 直接接收 File。预热后 64 MiB 跑 5 次，512 MiB 跑 3 次。同大小各方案摘要一致。表中为中位数，主线程响应指标为每轮 4 ms 计时器最大间隔的中位数，不含网络、原生文件桥、UI 渲染或落盘。

| 方案 | 64 MiB 耗时 | 512 MiB 耗时 | 512 MiB 主线程间隔 |
| --- | ---: | ---: | ---: |
| 当前分块方式，主线程 noble | 505 ms | 3,985 ms | 7.9 ms |
| Worker + noble | 534 ms | 3,975 ms | 4.7 ms |
| Worker + hash-wasm 4.13.0，仅隔离测试页允许 WASM 编译 | 307 ms | 2,539 ms | 4.9 ms |

本轮分块结果更接近上传代码，应和前文 64 MiB 单次校验区分。512 MiB 下 WASM 约快 1.57 倍。在 Worker 响应上复用[线上内嵌页的 CSP](../server/internal/webui/embed.go#L13)时实际出现编译错误，只有隔离测试页加入 `wasm-unsafe-eval` 后完成对照。保留现有策略和 JS 路径。

[独立文件工具](../web/src/lib/secureRelay.ts#L91)把 WebSocket 缓冲和待处理字节合计为背压。该浏览器仅在 RTCDataChannel 上检测到 `onbufferedamountlow`，无法直接替换 WS 等待逻辑。[OPFS 暂存](../web/src/lib/downloadStore.ts#L10)继续按需开启，先解决异常退出后的跨标签页残留清理。

### 架构取舍

- **Windows 和服务端**保留当前分发方式。优先将[Windows 服务状态查询](../client/src-tauri/src/host_manager.rs#L242)改用系统服务 API，并区分未安装、权限不足和停止。可见窗口[每 5 秒查询](../web/src/hooks/useHostRuntime.ts#L37)，此项收益在减少进程和文本解析，未量化串流收益。
- **桌面依赖**用 `cargo tree --locked --offline -e normal --features custom-protocol --target <目标>` 核对 macOS ARM64、Windows MSVC x64、Linux GNU x64。三者都有 hyper、ureq、ring，均未列出 reqwest。缺少同功能打包对照，暂不换 HTTP 和签名库。
- **协议和中继**分开测[发起连接](../web/src/App.tsx#L505)到授权、首帧的耗时及多流竞争下的尾延迟。配对局部操作不能代表全程。中继的 [40 ms 轮询](../server/internal/relay/ws_relay.go#L507)限于等待桌面授权，[10 ms 重试](../server/internal/relay/ws_relay.go#L250)只在有序队列字节预留失败时启动。保持现有协议及旧端兼容。
- **平台界面和媒体**保留原生 HUD。Linux 的 [godbus](../server/internal/hostagent/capture_linux_wayland.go#L239) 和 [libyuv](../server/internal/mediaconvert/libyuv_linux.h#L24) 已有开关，默认切换前验证真实桌面授权、撤销、输入、动态库符号和色差。Android [AudioTrack](../mobile/android/app/src/main/java/com/xdesk/mobile/stream/LowLatencyAudioPlayer.kt#L98) 已重试短写并统计丢弃，Oboe 仍需同机同音频路由对照。

## 本轮实施与回归

2026-12-31，工作区改动，未发布。以下记录更新前文的选型建议。

| 模块 | 已实施 | 验证和保留项 |
| --- | --- | --- |
| SQLite | [账号快照](../server/internal/store/account_sync.go)、升级清单、用户、会话、网络设置、审计列表、二次验证和更新目标等独立读取走 WAL 读池 | 单写连接保留事务内读取、写入和带 RETURNING 的变更。内存数据库与读池不可用时沿用原连接。持有未提交写事务时验证可见性和读进度 |
| Windows 服务 | [服务管理器](../client/src-tauri/src/host_manager.rs)调用 SCM 获取状态，去掉 sc 子进程和语言相关文本解析 | 仅服务不存在时返回未安装，权限及其他错误向调用方返回。查询函数用 windows 0.58 独立通过 x86_64-pc-windows-msvc 的 cargo check，未签包上机 |
| 桌面窗口 | [目录选择](../client/src-tauri/src/local_files.rs)统一用已注册的 dialog 插件，保留窗口授权和路径检查。[会话变化](../client/src-tauri/src/host_sessions.rs)只发送变化通知，主窗口和悬浮窗分别读数量和列表 | 可见窗口改用事件触发及 10 秒兜底刷新。Host 本地监视器保留。修复启动时设备页错过已缓存偏好通知的问题，确认刷新后可显示最近连接请求 |
| 上传 | [大文件上传](../web/src/lib/transfers.ts)在浏览器 File ≥ 1 MiB 时复用校验 Worker，每次读取 384 KiB | 验证 CSP 下的打包 Worker、取消、失败回退和摘要一致性。原生文件桥与小文件仍在页面分块读取。不改变 WS、下载暂存策略和断点协议 |
| Windows 编码 | [AMD VPP 候选](../server/internal/hostagent/encode/ffmpeg_gpu.go)使用显式限幅 BT.709，保留原有候选列表 | 仅通过 XDESK_AMD_VPP=1 选择，默认关闭。Windows amd64 采集包交叉构建成功。仍缺新版 Host 的实际 GPU 色卡和动态桌面验证 |
| Linux | [X11](../server/internal/hostagent/capture/x11_shm_linux.go)在可选进程内路径自动尝试 MIT-SHM、libyuv。兼容 Alpine 的 libyuv.so。进程内 Wayland 媒体默认用 godbus | [Linux 虚拟机对照](stream-performance.md#进程内-x11-取帧与转色)。可独立关闭共享内存和 libyuv。Wayland 在请求授权前选择客户端，拒绝后不切换来源，GStreamer 仍需 Python |

Go 全量回归 55 个有测试的包通过，另有 7 个包没有测试文件。store 和 hostagent/encode 通过 race。macOS Rust 库 82 项、Web 单测 144 项通过。前端生产构建、类型检查通过。29 个 Web UI 测试文件全部通过，使用 Chromium 和模拟桌面 IPC，尚未覆盖安装版原生系统弹窗或实际 Windows 服务运行。

## 外围组件增补复核

2026-12-31，基于当前工作区。下面保留改动前的选型评估与临时 Go overlay 结果。后续实现及验证见[外围组件实施与对照](#外围组件实施与对照)。

### 优先处理的四项

1. [Host 下载限速](../server/internal/hostagent/filetransfer/file_browser.go#L478)在每个非末尾块发送完成后再等待完整的块时间。下表实测支持使用 `golang.org/x/time/rate`。正式接入时保留无限速分支的主动让出、64 KiB/s 下限、取消和交互消息优先级。测试中只在限速分支等待，需另测动态调速、断点续传和共享通道。Web 上传也采用发送后等待，需独立测量。
2. [WebRTC 选码](../server/internal/hostagent/transport_webrtc.go#L27)缺少媒体段判断。构造含可用 H.264 和第二段 H.265 的 SDP，三个样本均经 Pion 解析。请求 HEVC 且模拟 Windows 时，第二段端口为零、标记 inactive、有效 recvonly 三种情况下都选了 HEVC。前两种误选可复现，仅覆盖选码函数。建议用 Pion 解析后按可接收视频段、方向和有效负载类型筛选，并保留平台能力约束。需补测只有不可用视频段时的处理。
3. [桌面端语言](../client/src-tauri/src/i18n.rs#L16)传 en-US，[Windows 提权助手](../server/internal/hostagent/winservice/elevation_windows.go#L216)只把 en 当成英文，实际输入 en-US 会写成 zh，而 [hostlang](../server/internal/hostagent/hostlang/locale.go#L8)只认 en-US。建议统一传递完整语言标签，兼容已有短标签。影响经助手内部本地化的消息，未在 Windows 实际触发 UAC。
4. [Windows 盘符枚举](../server/internal/hostagent/filetransfer/file_browser.go#L80)逐盘 Stat，只在请求驱动器根列表时调用。可改用 [GetLogicalDrives](https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-getlogicaldrives)，沿用当前交互用户的文件访问范围。列出盘符和成功打开目录分别验证。未验证离线映射盘耗时，也未证明与历史 WS 中断有关。另补 Windows 保留名、尾点和尾空格的跨端文件名测试。

### 限速对照

M1 Pro，调用实际 fs.get 处理函数，读取本地 2 MiB 文件，64 个 32 KiB 块。传输通道始终就绪，每块在发送回调注入固定等待。统计从任务开始到结束的有效吞吐，含文件校验，检查发送块数和完成结果。每格三轮中位数，单位 MiB/s，设定上限 4 MiB/s。

| 每块模拟发送耗时 | 现有发送后等待 | 扣除本块已用时间 | x/time/rate v0.5.0 |
| --- | ---: | ---: | ---: |
| 0 ms | 3.470 | 3.611 | 4.032 |
| 3 ms | 2.533 | 3.734 | 4.007 |
| 10 ms | 1.576 | 2.648 | 2.831 |

令牌桶突发容量为一块，首块立即放行，短样本可略超设定平均值。临时版本通过下载和文件作用域相关测试。这组数据只衡量限速等待，不包含真实 WS 传输或远端写盘。评估时 go.mod 未直接声明 x/time，已解析的模块图含该版本。

### 其余建议的适用条件

- **系统接口**。Linux 的 X11 隐私模式只保存亮度，值得用 RandR 保存完整通道曲线。Mutter 已备份曲线并核验是否仍应恢复，改用 godbus 时必须保持这些行为和独立恢复进程。锁屏应确认实际状态。Windows 同意弹窗已有 20 秒外层截止和取消拒绝，原生替换需验证默认拒绝、超时关闭、取消和正确桌面。本轮没有这些系统调用的计时。
- **保留语义**。[Go CrossOriginProtection](https://pkg.go.dev/net/http#CrossOriginProtection)的检查范围与项目浏览器会话规则不同。保留会话标记及 HTTPS 来源约束。AV1 IVF 读取还有帧长上限、首帧检查和压力统计。服务日志由父、子进程共同追加，单进程字节计数会漏记。服务安装选项白名单有单独用途。
- **客户端**。Web 和 Android CSV 数据字段都先去除前导空白再检查公式前缀。表头转义、跨软件导入兼容性仍可补测。Android 导出时间格式器在局部创建。桌面密钥存储迁移应独立评估系统凭据存储、服务与用户身份及升级回滚。站点框架、导航和系统监控库替换缺少性能依据，macOS 还有其他 CGO 绑定。
- **构建发布**。现有更新说明中的重要标记已是 JSON，迁移到独立元数据资产时需保留老版本读取。Pages 核验为逐文件重试并比对内容，可评估有界并发。VMAF 可用时才有第二次解码，改为单遍前需核对 SSIM、PSNR 的统计口径和历史基线。图标、打包与镜像晋升工具的耗时和产物等价性待测。

## 外围组件实施与对照

2026-12-31，未发布的本地工作区。实机程序和已安装客户端分开测试，详见[验收记录](v0.6.4-acceptance.md#12-月-31-日外围组件与-windows-复测)。

### 运行路径

- [下载](../server/internal/hostagent/filetransfer/file_browser.go)使用已锁定的 x/time/rate v0.5.0。每个任务单独限速，突发量为一个 32 KiB 块，保留 64 KiB/s 下限、不限速让出、取消和通道积压检查。调速命令到达时更新令牌桶。虚拟时钟测试从第 2 块续传，中途调整带宽并模拟控制通道繁忙，四块在 0、500、850、1100 ms 送出。ZIP 用标准库识别常见媒体并核对后缀，保留大小超限时重试压缩，以及 7z、XZ、Zstd 签名。PDF 内容差异较大，继续压缩。
- [Web 上传](../web/src/lib/transfers.ts)把读取、发送和等待缓冲区的时间计入下一块间隔，保留手动和自动限速。M1 Pro、Node 24，2 MiB、64 块、4 MiB/s，计入校验，探测立即返回，未含网络和对端确认。每组 3 次中位数如下。短样本存在首块和计时器误差，不保证无阻塞时提速。

| 每块模拟发送耗时 | 原上传 MiB/s | 新上传 MiB/s |
| --- | ---: | ---: |
| 0 ms | 3.872 | 3.733 |
| 3 ms | 2.674 | 4.080 |
| 10 ms | 1.535 | 2.496 |

- [WebRTC](../server/internal/hostagent/transport_webrtc.go)用 Pion SDP 对照各视频段自身的格式列表、方向和端口。过滤音频、停用、仅发送、错误载荷与未声明的编码。没有兼容视频轨时结束协商。已覆盖会话级方向及媒体段覆盖，未做跨浏览器真机协商矩阵。
- [重试](../server/internal/hostagent/retry/startup_retry.go)保留启动退避上限，常规等待在原间隔的 80% 到 100% 之间随机取值。Host 信令通常等待 2.4 到 3 秒。登录、注册、设备登记及信令握手遇到 429、503 时解析 Retry-After 的秒数或 HTTP 日期，最长等待 30 秒，较长提示会截断。协议握手失败的退出条件保持原样。未测大规模同时重连。
- Windows 盘符枚举直接读取当前用户上下文的 GetLogicalDrives。文件接收按 Windows 主文件名处理保留名和尾随点、空格。Host 和提权助手统一语言标签。确认框用原生 MessageBox，默认“否”，保留重叠拒绝和 20 秒截止。取消时只向当前弹框线程的对话框投递拒绝。
- Linux 新黑屏使用 [RandR](../server/internal/hostagent/privacy/gamma_x11_linux.go) 或 [godbus](../server/internal/hostagent/privacy/gamma_mutter_linux.go)，移除了嵌入的 Python 黑屏脚本。Mutter 按 [GNOME DisplayConfig 接口](https://raw.githubusercontent.com/GNOME/mutter/main/data/dbus-interfaces/org.gnome.Mutter.DisplayConfig.xml)读取活动 CRTC 和稳定标识，X11 按 CRTC 和关联输出识别。写前登记三色曲线，写后读回，恢复时仅覆盖全零曲线。旧亮度恢复记录仍能调用 xrandr。锁屏改用 logind D-Bus 通知及 LockedHint 读回，未获状态确认时报告失败。
- macOS 静音优先用 CoreAudio，按原设备 UID 恢复。缺少可写静音属性时保留 AppleScript 兼容路径并核对输出设备。启动器图标改用 AppKit 的 NSWorkspace 和 32×32 位图，保留 PNG 体积限制。M1 Pro 调试构建，连续读取系统计算器图标，首轮原脚本 414 ms、进程内 227 ms，后 5 轮中位数分别为 200.49 和 1.03 ms。样本只测取图标和编码，不含用户选择文件的时间。
- Web 和 Android 审计 CSV 的表头和数据使用相同字段转义。Android 的两套表头改成独立资源项，含逗号的翻译仍只占一列。

### 构建与保留项

- [视频质量脚本](../scripts/vmaf-baseline.sh)在有 libvmaf 时改为单遍分流，沿用 FFmpeg 的 SSIM All 和 PSNR average。Mac FFmpeg 9.0，720p30、2 秒 testsrc2、H.264 3 Mbit/s，三轮交错运行。新旧均为 VMAF 96.425、SSIM 0.995798、PSNR 44.636175 dB，中位耗时 0.600 → 0.554 秒。原片自对照均为 99.762、1.000000、inf，0.488 → 0.407 秒。基准 96.4 通过，99.0 按设定阈值失败。Alpine FFmpeg 8.1.4 无 libvmaf，压缩样本后两项相同。测试工具未打入发布包。
- Pages 文件验证并发上限为 4，8 个文件各自保留 45 次上限及逐字节检查。模拟全部匹配时共 8 次请求，单个清单持续失配时该文件重试至上限并返回失败，其他文件各 1 次。未部署或测量 CDN。发布策略通过 reader 参数读取指定版本的文件，移除对生成函数全局变量的修改。
- 保留 Accept-Language 现有规则。M1 Pro 单样本 zh-CN,zh;q=0.9,en;q=0.8，现有 504.7 ns、8 B、1 次分配，x/text v0.21.0 ParseAcceptLanguage 为 1172 ns、960 B、16 次分配。两者对非法权重和部分无效列表处理不同。
- 保留图标生成流程。Pillow 12.2 默认 ICNS 缺少 icp4、icp5、icp6，体积由 1,289,790 增至 1,384,683 字节。ICO 默认增加 24 px，体积由 81,733 增至 94,561 字节。现有图标哈希通过。未用默认编码覆盖发布资源。
- Windows 应用选择器仍需保留对未解析快捷方式、参数和本地目标的检查。安装卸载、凭据存储、浏览器来源约束、IVF、跨进程日志、系统指标、路由和发布资产迁移保留原方案。没有证据支持整套替换后的行为等价和收益。
