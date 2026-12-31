# XDesk 串流性能 Phase 0 审计报告（编码参数 & 解码渲染路径）

本文档记录 M1 阶段对 XDesk 现有**编码管线**与**解码渲染管线**的逐路径代码审计结果，作为阶段 1 参数调优与阶段 5 解码渲染补缺口的基线依据。

---

## 一、全平台编码路径参数审计

| 路径 | 文件 | B 帧 | Lookahead / 延迟 | VBV / 码控 | GOP | 审计结论与处理 |
|---|---|---|---|---|---|---|
| Windows 原生 MFT (H.264/HEVC) | `server/internal/hostagent/capture/mft_windows.go` | `0` (`AVEncMPVDefaultBP=0`) | `MF_LOW_LATENCY=1` | Mean + Max=1.5x；支持 `retune` 热调码率 | 原为 `max(15, fps)` (~1s) → **已改为默认 10s** (`nativeGOPFrames`) | 已消除 1s 周期性 IDR 尖峰；支持 `XDESK_GOP_SECONDS` / `XDESK_RECOVERY_BASELINE=1` 回退；静止桌面由 `desktopDue` 1s 节拍维持 |
| macOS VideoToolbox (H.264/HEVC) | `server/internal/hostagent/capture/capture_darwin.m` | `AllowFrameReordering=false` | `RealTime=true`, `MaxFrameDelayCount=0` | `AverageBitRate` + `DataRateLimits=1.5x/1s` | 原为 `max(15, fps*2)` (~2s) → **已改为默认 10s** (`gopSeconds`) | 已降低周期性 IDR 频率；`scheduleIdleRefresh` 在画面静止 1s 后补发一帧静帧刷新 |
| Linux X11 `av1_nvenc` / `av1_vaapi` | `server/internal/hostagent/capture/capture_linux.go` | `-bf 0` | NVENC: `-preset p1 -tune ull -zerolatency 1 -delay 0`; VAAPI: `-async_depth 1` | `-b:v = -maxrate`, `-bufsize = 2x` | `max(15, fps)` (~1s) | 低延迟标志完整；ffmpeg 子进程无运行中动态 IDR 接口，保留 1s GOP 直至阶段 3.2 进程内化 |
| Linux X11 `h264_nvenc` (4:2:0 / 4:4:4) | `server/internal/hostagent/capture/capture_linux.go` | `-bf 0` | 原有 `-preset p1 -tune ull -zerolatency 1`，**缺少 `-delay 0`** → **已补齐** | `-rc vbr`, `-b:v = -maxrate`, `-bufsize = 2x` | `max(15, fps)` (~1s) | 补齐 `-delay 0`，与 `av1_nvenc` 对齐，消除驱动端额外帧缓冲 |
| Linux X11/KMS `h264_vaapi` | `server/internal/hostagent/capture/capture_linux.go` | `-bf 0` | 原**缺少 `-async_depth 1`** → **已补齐** | `-rc_mode VBR`, `-b:v = -maxrate`, `-bufsize = 2x` | `max(15, fps)` (~1s) | 补齐 `-async_depth 1`，与 `av1_vaapi` 对齐 |
| Linux `libx264` (4:2:0 / 4:4:4) | `server/internal/hostagent/capture/capture_linux.go` | `-bf 0` | `-preset ultrafast -tune zerolatency` | `-bufsize = x264Buffer(kbps)` (0.5s) | `max(15, fps)` (~1s) | 参数已最优（零 lookahead + 半秒 VBV）；二期替换为进程内 OpenH264 |
| Linux Wayland GStreamer | `server/internal/hostagent/capture_linux_wayland.go` | 无 B 帧 (`tune=zerolatency`) | `x264enc tune=zerolatency speed-preset=ultrafast` | 固定码率 | 默认 | 保留为默认路径和同一授权内的回退路径 |

---

## 二、全平台解码与渲染路径审计（阶段 5 输入）

| 平台 | 文件 | 硬件解码 | 渲染路径 / CPU 回读 | 队列与同步策略 | 阶段 5 待补缺口 |
|---|---|---|---|---|---|
| **Windows 原生 Viewer** | `server/internal/viewer/decode_windows.go`, `render_windows.go` | D3D11 + MFT 硬解（含 HDR10） | D3D11 NV12/AYUV SRV 直出，无 CPU 回读 | `DXGI_SWAP_EFFECT_FLIP_DISCARD`, `BufferCount=2`, `Present(0, 0)`（无强制 vsync 阻塞）；`decoderQueue` 满时丢旧保新 IDR | 良好；阶段 5 可核查 4:4:4 硬件覆盖及 `DXGI_SWAP_CHAIN_FLAG_ALLOW_TEARING` 延迟收益 |
| **macOS 原生 Viewer** | `server/internal/viewer/ui_decode_darwin.m` | VideoToolbox 硬解（`EnableHardwareAcceleratedVideoDecoder=YES`） | `CVPixelBufferGetIOSurface` 直接绑定 `CALayer.contents`，零拷贝无 CPU 回读 | 原子替换 `pendingImage`（永远只显示最新帧，无队列堆积） | 良好；阶段 5 核查 HDR 路径与 120Hz ProMotion 帧步调 |
| **Linux 原生 Viewer** | `server/internal/viewer/ui_linux_decode.c` | `libavcodec` + hwcontext | 默认使用 `av_hwframe_transfer_data`。设置 `XDESK_LINUX_DIRECT_MAP=1` 后优先尝试 VAAPI 只读直接映射 NV12，保留帧引用至 SDL 上传或被新帧覆盖。失败时自动回退，仍有 CPU 访问和纹理上传；YUV444P→RGBA32 已优化为查表 + 4 像素循环展开 | 单缓冲覆盖显示最新帧 | **阶段 5 重点**：VAAPI/DMA-BUF 纹理直出到 EGL/OpenGL 或 `libplacebo`（LGPL），彻底消除 GPU→CPU 回读；CPU 兜底可进一步评估 Google `libyuv`（BSD-3） |
| **Web (WS Relay)** | `web/src/lib/wsRelayPlayer.ts`, `wsRelayVideo.ts`, `wsRelayWebGL.ts` | WebCodecs `VideoDecoder` (`optimizeForLatency: true`, `prefer-hardware`) | OffscreenCanvas + Worker + WebGL2 (`desynchronized: true`)，无 CPU 回读 | 保留最新 `pending` 帧，`requestAnimationFrame` 绘制；**已新增 decode→paint P50/P95 统计** | 良好；阶段 5 评估 WebRTC `<video>` 路径的 `jitterBufferTarget` / `playoutDelayHint` |
| **Web (WebRTC)** | `web/src/hooks/useStreamConnection.ts`, `useStreamStatsAndAbr.ts` | 浏览器内置 WebRTC 硬解 | `<video>` 元素渲染 | 依赖浏览器默认 jitter buffer | **阶段 5 重点**：审计并调低 `RTCRtpReceiver.playoutDelayHint` / `jitterBufferTarget` |
| **Android** | `mobile/android/.../HardwareVideoDecoder.kt`, `DecoderFrameQueue.kt` | MediaCodec 硬解直出 Surface | Surface 零拷贝 | `DecoderFrameQueue` 控制缓冲 | 阶段 2/5 补充能力协商与 `KEY_LOW_LATENCY` 配置核查 |

---

## 三、阶段 0 观测与验证命令

- 自动化回归与基准测试：`bash scripts/stream-baseline.sh --race`
- 弱网矩阵配置参考：`bash scripts/stream-baseline.sh --netem-help`
- 画质 VMAF/SSIM 护栏：`bash scripts/vmaf-baseline.sh --synthetic`（或对比实测录像 `bash scripts/vmaf-baseline.sh ref.mp4 enc.mp4 --max-drop 1.0`）
- 启用运行期分段延迟与恢复日志：`XDESK_RECOVERY_STATS=1`
- 长 GOP vs 基线 1s GOP A/B 对比：`XDESK_GOP_SECONDS=10` vs `XDESK_GOP_SECONDS=1`（或 `XDESK_RECOVERY_BASELINE=1`）

### Linux YUV444P 转换对比与 Vulkan 渲染检查

在仓库根目录运行 `scripts/check-linux-render.sh`。需要 C 编译器、pkg-config、SDL2、libavcodec、libavutil 和 libswscale 开发包。加上 `--vulkan` 可额外检查 libplacebo 和 Vulkan，需要这两个库的开发包及 Vulkan 驱动。脚本只构建临时程序，不改变客户端依赖。

在 Alpine Linux ARM64 虚拟机上，libswscale 9.5.104 与 Viewer 当前查表函数各预热一帧，再取十帧平均值。以下为一次 CPU 测试，输入为合成的 BT.709 色块与渐变，单位为毫秒/帧，不含解码、上传和显示。

| 分辨率 | 有限范围 LUT / swscale | 全范围 LUT / swscale |
|---|---|---|
| 1920×1080 | 4.99 / 4.10 | 4.82 / 4.15 |
| 2560×1440 | 8.77 / 7.37 | 8.61 / 7.16 |
| 3840×2160 | 19.14 / 15.88 | 19.53 / 16.01 |

查表路径按 BT.601、BT.709 及有限、全范围分别选择亮度和色度系数。本次 BT.709 合成样本中，两种范围的 RGB 分量最大绝对差均为 1，平均绝对差分别为 0.06 和 0.02。三个分辨率下 libswscale 均更快，切换默认实现前需在目标硬件复测。

libplacebo 7.360.1 在 Mesa llvmpipe 软件 Vulkan 上通过了黑、白、红三个像素的 YUV444P 到 RGBA 离屏校验。该检查主动回读结果，未覆盖硬解、DMA-BUF 导入或物理 GPU 呈现。真机复测时先核对脚本输出的 Vulkan 设备名。

同一虚拟机用 `scripts/vmaf-baseline.sh` 对合成 H.264 样本做离线校验。按 2500、5000、8000、15000 kbps 排列，SSIM 分别为 0.9688、0.9784、0.9846、0.9927，PSNR 分别为 34.96、37.38、39.17、43.29 dB。该环境缺少 libvmaf，VMAF 留空。线上弱网画质需使用实际采集和传输链路另测。

## X11 进程内编码的合成回归

在 Alpine 3.24.4 ARM64 虚拟机使用 FFmpeg 8.0（libavcodec 62.11.100）和 OpenH264 2.6.0，按 [C11 构建说明](../server/media/xdesk_media/README.md) 启用 `XDESK_TEST_OPENH264`，运行 `ctest --test-dir build/xdesk_media -V`。三次独立运行得到相同的下表结果。

`test_encoder.c` 在同一编码句柄上依次重放相同的 320×240 NV12 合成移动纹理。固定种子 7，30 fps，GOP 60。每段送入 300 帧，按 10 秒媒体时间统计所有编码包的字节数，包含关键帧，跳帧也计入时间分母。

| 目标 kbps | 编码输出 kbps | 出帧 | 跳帧 |
| ---: | ---: | ---: | ---: |
| 1200 | 1214.3 | 290 | 10 |
| 600 | 602.5 | 295 | 5 |

OpenH264 对请求的 profile 578 发出回退警告。测试检查两段首包均为关键帧，SPS 的 `profile_idc` 都是 66。另用 Xvfb 320×240、15 fps 验证 Host 收到调码请求后重新输出 SPS、PPS 和 IDR。以上只覆盖软件编码和虚拟显示，未测网络接收码率、重开耗时、实际呈现帧率或双设备延迟。

## Wayland 采集端的 DMA-BUF 回归

在 Alpine ARM64 虚拟机使用 FFmpeg 8.0、PipeWire 1.6.8 和 libva 1.23.0 构建[可选模块](../server/media/xdesk_media/README.md#wayland-dma-buf-capture)。`test_wayland.c` 使用真实 SPA 格式协商和模拟 GPU 调用，检查四种 RGB 布局、描述符边界、裁剪拒绝、先同步再归还、同步失败丢帧、静止刷新和暂停后不重播旧画面。`TestMediaWaylandPortal` 使用测试媒体库与独立套接字验证授权描述符传递、2400 → 1800 kbps 调码请求和同一门户内的回退。两项均未在真实桌面或 GPU 上测量。

双端实测时，在 Host 确认 `Wayland + PipeWire DMA-BUF + xdesk_media (h264_vaapi)`，接收端按下一节确认导入。核对两端 GPU 跟踪，检查稳定期是否发生原始视频帧的 CPU 映射、回读或上传。记录 VPP 和显示同步耗时、帧率及显存。压缩包仍经 CPU 传输。出现任一端回退时单独分段，不能记为全链路零拷贝样本。

## Linux Viewer 的 DMA-BUF 验收

设置 `XDESK_LINUX_DMABUF=1` 启动编译时具备 EGL、GLES2、SDL2 和 FFmpeg 开发头文件的 Linux Viewer。要求 VAAPI 解码输出 NV12，SDL 的 GLES2 渲染器支持外部 OES 纹理，EGL 支持相应缓冲区布局和修饰符。成功导入时日志出现 `VAAPI DMA-BUF import active`。驱动支持 EGL fence 时，Viewer 把旧纹理和对应解码表面保留到 fence 完成，队列上限为四组。缺少扩展、EGL 出错、队列满或关闭窗口时使用 `glFinish`。导入失败时本次会话回退到原有上传路径。 [EGL_KHR_fence_sync](https://github.com/KhronosGroup/EGL-Registry/blob/main/extensions/KHR/EGL_KHR_fence_sync.txt)

同一台设备、视频与码率对比普通上传、DMA-BUF 导入及 `XDESK_LINUX_DMABUF_FENCE=0` 的同步回收。保留驱动、SDL、FFmpeg 版本、导入日志及 GPU 跟踪。检查稳定播放阶段没有视频帧回读或 CPU 纹理上传，记录渲染线程 CPU、帧时 P95 和丢帧，验证旋转、截图、分辨率切换、重连、色彩、显存及关闭窗口后的资源释放。无 GPU 的回归使用模拟 fence 检查完成前的帧引用、队列上限和失败回退，硬件路径的性能和画面正确性仍待测。

## v0.6.4 本机回归记录

### 被控端的模块与测试入口

在 `server` 下运行 `go test -race ./internal/hostagent/...`。主包协调会话授权、路由、设备状态与平台回调。采集和编码生命周期由子包管理。

| 路径（相对 `internal/hostagent`） | 复查内容 |
| --- | --- |
| `capture`、`capturepipe`、`capturetest`、`encode` | 平台采集、帧读取、共享编码池、调码和回退，测试用媒体源与断言 |
| `adaptation`、`rtpsend`、`hostnet`、`retry`、`sysmetrics` | 带宽控制、分包、ICE 与唤醒、重试、负载采样 |
| `input`、`gamepad`、`audio`、`microphone`、`privacy` | 输入顺序和光标状态、手柄、音频与麦克风、黑屏静音和恢复 |
| `consent`、`controlwire`、`terminal`、`filetransfer`、`consoleuser`、`winservice`、`hostlang` | 本机确认、控制消息、终端与文件会话、Windows 用户与服务身份、本地化 |

在 Linux 安装媒体测试依赖后，按 [CI 的 C11 编码步骤](../.github/workflows/ci.yml) 运行 Xvfb 测试。将 `XDESK_MEDIA_LIBRARY` 指向专用共享库的绝对路径。X11 采集测试与链接系统 FFmpeg 的 Viewer 联调使用独立的测试进程，避免同名动态库影响编码器选择。

### 原生 Viewer 的模块与测试入口

在 `server` 目录执行 `go test -race ./internal/viewer/...`。末尾的 `/...` 会覆盖下表中的子包。顶层 `viewer` 负责会话和线路切换、输入授权、窗口事件及渲染线程调度。

| 路径（相对 `internal/viewer`） | 复查内容 |
| --- | --- |
| `reassembly`、`recovery`、`relayqueue` | RTP 重排与丢包反馈、修复等待时间、中继写队列和背压 |
| `decoder`、`audio` | 线路切换后的帧归属与关键帧恢复、Windows MFT 格式协商与样本收发、Opus 乱序及丢包补偿、WASAPI 与 AudioQueue 输出 |
| `inputqueue`、`gamepad`、`cursor`、`viewport` | 按键与鼠标事件顺序、手柄采样、光标图像、视口和坐标换算 |
| `display` | 屏幕清单、分辨率分组、标签切换与撤回、显示器操作应答和超时 |
| `clipboard` | 同步偏好、图片分片权限检查、文件通道去重和降权清理 |
| `desktop`、`upload`、`screenshot` | 桌面 IPC 和偏好保存、上传源校验与续传、截图转色和 PNG 写入 |

执行 `go test -race -count=10 ./internal/viewer/display ./internal/viewer/clipboard` 可单独复测切屏超时、过期应答和剪贴板权限切换。文件通道测试使用内存连接，不访问系统剪贴板。窗口事件和真实剪贴板读写仍需在对应平台验证。

Windows 的采集、解码、绘制和音频共用 `internal/wincom`。在 Windows 运行 `go test ./internal/wincom ./internal/viewer/...` 可检查 COM 初始化、MFT 结构布局和窗口集成。D3D11 纹理呈现、HDR10 输出和硬件解码仍需在具备相应能力的机器上验证。

### RTP 重组与码率控制

从 `server` 执行 `XDESK_LONG_REPLAY=1 go test -count=1 -v ./internal/viewer/reassembly -run '^TestRTPImpairedReplay$'`。每组在虚拟时钟上回放 7200 秒，每秒 60 帧，每帧 3 个合成 AVC 分片。固定种子 604，单向时间偏移 50 ms，抖动 ±4 ms，四分之一概率交换同帧后两个包。首帧与末尾 6 帧保证完整，以检查丢包后的恢复。短回归默认回放 120 秒。

| 设定丢包率 | 丢失包数 | 组装完整帧 / 432000 | 最多积压包数 | 最长连续缺帧 |
| --- | ---: | ---: | ---: | ---: |
| 0% | 0 | 432000 | 2 | 0 |
| 1% | 12905 | 419238 | 11 | 3 |
| 5% | 64660 | 370535 | 11 | 6 |

三组均按序恢复到最后一帧，待处理队列清空。这里统计重组器输出，未涉及解码、呈现、真实网络往返或连续运行两小时的资源占用。

另用 `go test ./internal/hostagent/adaptation -run TestJitterLossAndRecovery` 验证模拟 100 ms RTT、抖动、丢包和排队延迟下的降码率与恢复。使用同一组 0%、1%、5% 丢包反馈分两层复查。`TestMediaX11HotBitrate` 验证 Host 把目标码率从 2400 调至 1800 kbps 并写入采集通道。`TestMediaX11Retune` 从 Host 采集入口启动 Xvfb 回归，用同样的反馈驱动编码器，并检查切换首包。两项均连续三次通过。

### 编解码与合成画质

- Apple Silicon 上通过 VideoToolbox H.264、HEVC 突发帧、画面交接、HDR10 与 SDR 回退测试。测试用独立图层和合成画面。
- Alpine ARM64 上使用 FFmpeg 8.1.4 验证 AV1 120 FPS 配置下 3000 → 1500 kbps 的冷切换与预热切换、可变帧率管道、H.264 切换、HDR10 与 AV1 参考码流。
- `bash scripts/vmaf-baseline.sh --synthetic` 以 5 秒 1080p60 合成场景比较 FFmpeg CLI 的 libx264 低延迟输出。该工具链未包含 libvmaf，本次仅记录 SSIM 与 PSNR。这组结果不代表 X11 进程内编码器的画质。

| 目标 kbps | SSIM | PSNR dB |
| ---: | ---: | ---: |
| 2500 | 0.969363 | 35.02 |
| 5000 | 0.978513 | 37.38 |
| 8000 | 0.984695 | 39.18 |
| 15000 | 0.992694 | 43.31 |
