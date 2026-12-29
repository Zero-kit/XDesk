# XDesk P2P 与传输层演进设计文档

> 状态：已实现 WS 优先与后台直连升级、链路回退和会话授权。物理网络、硬件编码与各平台表现以真机回归为准。
> 更新日期：2026-12-27
> 适用范围：`server/internal/viewer`、`server/internal/hostagent`、`server/internal/qstream`、`server/internal/relay`、`web/src/hooks/useStreamConnection.ts`

自动模式观看 Android 屏幕共享时，Web 优先尝试 WebRTC，保留浏览器支持的所有视频编码。原生 Viewer 和 Android 先尝试 QUIC。手机只输出一路固定规格，观看端不等待桌面显示器列表，也不发送修改该规格的请求。直连不可用时可回退到中转。

控制桌面主屏时，具备 WebCodecs 和视频帧回调的 Web 浏览器可先使用中转建立首帧，再在后台探测 WebRTC。原生 Viewer 和 Android 控制桌面主屏时，自动模式先连中转，再后台依次尝试 QUIC 和 WebRTC 直连。原生端收到可独立解码的 H.264 / H.265 / AV1 关键帧后切源，并等待渲染回执，再启动约 6 秒的中转热备计时。热备期间被控端暂停中转媒体、拒绝中转输入。直连在此期间失效时恢复中转并请求关键帧，热备关闭后若直连断开，原生端立即重连一次 WS，后续连接失败再按常规间隔重试。副屏、隐私开关等待确认、文件传输、按键仍被按住等情况下延后切换。稳定的隐私黑屏和静音由主机统一保持。候选连接沿用当前状态，用户手动恢复显示后再次探测也不会重新套用自动黑屏。统一的 `DesktopSession`、编码器复用约束和逐帧渲染代际校验仍是下文的架构目标。

开启自适应码率时，支持在线调整码率的 VideoToolbox 和 Windows 硬件 MFT 管线从当前编码速率开始交接。直连上限提高时，每次健康的接收端反馈最多提速 25%，以用户设置为上限。出现额外排队延迟或丢帧时结束快速提速，沿用常规拥塞控制。

原生会话的手动重连与传输模式切换由主会话发起。正在运行的直连交接会取消，本次主动重连不会由交接清理流程再发起一次自动回退。

Go 原生查看器解码最长 60 毫秒的 Opus 音频包。短暂重排后仍缺包时，按最近一次可解码包的样本数做补偿。解码器不支持该长度的补偿时，尝试分段处理，剩余时长用静音填充。参见 [Opus RTP 载荷格式](https://www.rfc-editor.org/rfc/rfc7587.html)。

### 判断实际线路

串流窗口的性能监控显示当前线路。确认连接方向时，先看审计页的「来源 → 目标」。自动模式从 WS 起播，连接记录显示起始方式。后台候选失败时静默清理。旧 WS 退出热备时，在 `rtc.hangup` 的顶层发送 `successor_session_id`。服务端校验登录会话、目标设备与候选归属后，把原始开始时间和操作来源交给接替线路，最终断开只记录一次。

只有同一登录会话、同一目标设备上仍在使用的 WS 桌面连接可以发起后台直连升级。服务端校验中继路由和审计归属，被控端在接收候选及接入时复核原连接。文件管理、终端和工作台各自独立审计，无法向桌面传递隐私状态。移动端共享屏幕只接收观看请求，服务端和共享端都会拒绝桌面工具请求。

| 排查阶段 | 可观察的信号 |
| --- | --- |
| 控制端延后探测 | `viewer.log` 的 `direct probe deferred` 会区分主屏信息缺失、按键占用、等待隐私确认等情况。缺失显示器清单时每 15 秒最多补拉一次。 |
| 控制通道已通 | `channels ready` 表示直连接收条件已满足。关键帧先到时，候选可以等待控制通道就绪，WS 继续显示。 |
| 画面切换 | `host.log` 的 `candidate promoted` 表示主机收到切换指令。原生端 `viewer.log` 的 `direct frame presented` 表示直连画面已实际显示。 |
| 直连失效 | `resumed warm relay` 表示恢复了热备 WS。`opening replacement relay` 表示需要重新建立中转。 |

Windows 日志目录为 `%USERPROFILE%\.xdesk`，macOS 为 `~/.xdesk`。对照同一时间段、同一方向的日志，并留意控制端和被控端是否均已更新。

## 信令与控制协议

各端只使用一种消息格式。服务端、桌面组件、Web 和 Android 须配套升级或回滚。Web 信令从 `POST /api/auth/ws-ticket` 取票至收到 `ws.ready` 合计限时 10 秒。连接 `/ws` 时指定 `role=controller` 或 `role=host`。首条消息须为文本，类型为 `ws.ready`，并包含非空字符串 `to`。客户端完成校验后才发送心跳、发起会话或处理设备指令。端口转发结果成功时 `ok` 为真且无错误信息，失败时须提供错误信息。QUIC 通过 ALPN `xdesk-quic` 标识应用。

### 视频协商

- H.264、H.265 和 AV1 是视频编码。WebRTC 以 SDP 协商 RTP 载荷，换编码时重新协商。AV1 通过 RTP 分片传送，接收方按帧恢复带大小字段的 OBU。接入 AV1 时需要可用的序列头和关键帧。手机共享的一路编码由多个观看者共用，单个观看者无法切换它。
- WS 中转视频标志字节中 `0x01` 表示关键帧，`0x02` 表示 HEVC，`0x04` 表示 AV1，`0x08` 表示 HDR10。QUIC 在编码字节中使用 `0x80` 标识 HDR10。只允许 HEVC 携带 HDR10，切回 SDR 时清除标记。现有字段即可承载这些标记，每帧长度不变。
- 实验性 HDR10 默认关闭。支持 HDR 显示和硬解的 Windows、macOS 或 Android 原生端可经 QUIC 或 WS 请求 `hdr10`，编码选自动或 H.265、色度为 4:2:0，并使用本地光标。Windows 主机从已开启 HDR 的屏幕采集浮点 scRGB，经 GPU 转换为 P010，输出 HEVC Main10。发送前验证首帧的有限范围、PQ 和 BT.2020 信令。WebRTC、仅观看和内嵌光标走 SDR。
- Windows 控制端使用 Media Foundation 将 HEVC Main10 硬解为 D3D11 P010 纹理，检查查看器所在屏幕已开启 HDR 且每通道至少 10 位，通过支持 PQ 和 BT.2020 的 10 位交换链呈现。若硬解或显示失败，或窗口移至 SDR 屏幕，控制端重新请求 SDR，优先保留 H.265。同一查看器的后续切线与自动重连沿用该结果。关闭窗口并重新连接会重新检测。
- Web 的 4:4:4 文字模式在初始 `rtc.offer.payload` 中请求 `codec=h264`、`chroma_444=true`。后续通过 `stream.prefs` 请求切换，需要改变 RTP 编码时重新协商。桌面主机在 `stream.state` 同时返回请求值 `requested_chroma_444` 和按码流确认的实际值 `chroma_444`。Web 忽略旧请求、空采集管线和错误状态，连接后最多等待 12 秒。
- 若主机实际输出 4:2:0，Web 取消 4:4:4 高亮并提示降级。WS 的 High 4:4:4 解码先尝试硬件，再尝试默认解码器。两者失败时请求 4:2:0。WebRTC 没有对应错误回调，收到视频数据但请求关键帧后仍未出图时，Web 在原本重启采集的恢复阶段尝试 4:2:0。没有收到数据的网络中断沿用原恢复流程。

### 控制消息

- Web 自动剪贴板下的 Ctrl/Cmd+V 和触屏软键盘的「粘贴」等待远端写入。`clipboard.text` 或最后一个 `clipboard.image.chunk` 携带非空短字符串 `paste_id`。主机在系统写入结束后返回同号 `clipboard.ack` 和布尔值 `ok`。只有当前请求在 6 秒内收到成功回执才发送一次 V 按下和释放。物理修饰键照常释放，确认时临时补按已释放的键。失焦、隐藏、断开、切换链路或进入仅观看会取消待处理的粘贴。普通同步与模拟键入不触发此组合键。
- Web 麦克风单向发往桌面主机。`mic.start` 带非零 32 位 `mic` 请求号。主机成功打开虚拟输入后返回同号 `mic.ack`，`ok=true` 时才开始转发。主机按会话与请求号共同匹配，拒绝并发占用和未确认的音频。`mic.stop` 使用相同请求号，写入失败或 5 秒无帧时主机释放该输入。Web 采集获准后等待就绪和确认最多 6 秒。主机仅在实际写入虚拟设备成功后，约每 2 秒再次发送同号 `mic.ack`（`ok=true`）续期。Web 连续 6 秒未收到续期即停止采集。页面隐藏、进入仅观看、断开或链路切换时也会停止，恢复后需再次开启并授权。
- 请求 `remote_cursor=true` 时，若主机既无法在视频中合成光标，也无法提供独立光标层（例如 Windows 回退至原生 MFT 采集），主机在 `stream.state` 中发送 `remote_cursor_unavailable=true`。控制端仅在当前请求仍为远程光标、有实际采集管线且没有错误时恢复本地指针。恢复视频不代表硬件光标已合成。
- `cursor.state` 通过可靠通道传递。解锁时 `x`、`y` 为当前采集区域内的无符号 16 位坐标，左上角为 `0, 0`，右下角为 `65535, 65535`。坐标缺失、越界或只收到一个轴时不移动本机指针。接收方只在自动模式、窗口前台且允许控制时对齐，使用视频实际显示区域扣除黑边。
- Wayland 主机通过桌面门户授权的 RemoteDesktop 会话接收键鼠输入。自动锁鼠需要指针控制权限和 PipeWire 的 `SPA_META_Cursor`。主机另开同一门户会话的受限连接，仅观察已选屏幕的光标元数据。主机结合光标可见性和已发送的指针移动推断锁定状态，缺少元数据时仍可手动切换相对或绝对模式。
- Web 和桌面 WebView 在控制模式下请求远程光标时，同时发送 `stream.prefs` 的 `remote_cursor=true` 和 `cursor_overlay=true`。主机用 `stream.state.cursor_overlay` 明确回传布尔值。仅当选用独立光标元数据时才返回 `true`。在同一元数据流上切换本地与远程光标可以保留自动锁鼠，无需重启采集。仅观看、其他控制端或门户不支持元数据时，远程光标优先嵌入视频，此时没有独立光标状态。
- 独立光标层复用 `cursor.image`，用 `cursor.position` 发送 `visible` 和归一化到 0–1 的 `x`、`y`。位置不变时不重复发送，拥塞时跳过中间移动，本地光标模式不发送位置。取消叠加时主机回传 `cursor_overlay=false`。观察失败时还会返回 `remote_cursor_unavailable=true`，控制端恢复本地指针。
- `cursor.image` 的 `hash` 包含图案、尺寸和热点。发送端成功排队后、接收端收到消息时分别更新容量为 64 的 LRU。解码完成顺序不改变缓存顺序，迟到的图案不能覆盖当前指针。
- 桌面被控端在信令建立及隐私状态改变时发送 `device.privacy`，其中 `privacy_active` 为布尔值。服务端将状态绑定到当前主机连接，通过 `device.status` 和设备列表同步。隐私开启时立即清空服务端预览、结束等待并停止后续截图，客户端收到通知后清图并停止刷新。隐私状态不改变远控权限。
- 预览通过 `device.preview.req` 请求。服务端合并同时到达的请求，按主机生成一次性 `session_id`。被控端将原值放进 JPEG 上传的 `X-XDesk-Preview-Request` 请求头。服务端只接受本轮请求的结果，等待上限为 4.5 秒，缓存最多 20 秒。切换主机连接或启用隐私模式会让未完成的请求失效。服务端与被控端须配套升级。
- 文件块统一使用二进制，依次为 1 字节方向、1 字节 ID 长度、UTF-8 ID、大端 32 位块序号和原始数据。首块从续传位置计为 0。接收方验证 SHA-256 并落盘后回传 `file.ack`。原生上传等待同一 ID 的回执，确认前保持原传输线路。
- WebRTC 与 QUIC 只使用本服务下发的探测地址。禁用内置服务后若未指定其他 STUN/TURN，`/api/ice` 返回空列表，清除缓存。请求失败可保留同一会话先前获得的列表。


| 载荷 | 线格式和规则 |
| --- | --- |
| 绝对移动 | 固定 9 字节。依次为 `0x11`、无符号 16 位 X、Y 坐标和非零 32 位 `pointer_seq`，均为大端序。横纵坐标均映射到 0–65535。 |
| 绝对点击 | 可靠通道中带 `has_xy` 的 `mb` 与绝对移动共用 `pointer_seq`。序号按会话递增，回绕跳过 0，按半区间比较。被控端丢弃重复或迟到的移动包，可靠按键按给定坐标执行。如果已有更新的移动，按键执行后恢复到最新坐标。 |
| 相对移动与滚轮 | 均为 5 字节。分别以 `0x10` 和 `0x12` 开头，后接两个大端有符号 16 位增量。 |
| 麦克风音频 | 有序可靠控制通道，每帧 645 字节。`0x05` 后接 4 字节大端无符号 `mic` 请求号和 640 字节 PCM16LE 单声道数据（16 kHz，每帧 20 ms，共 320 个采样）。WS 外层再加控制通道标识 `0x03`。队列拥塞时丢弃音频，避免阻塞输入。 |
| 手柄状态 | 固定 18 字节。依次为 `0x13`、槽位 0–3、16 位按键掩码、两个 8 位扳机值、四个有符号 16 位摇杆值和非零 32 位序号。多字节数字均用大端序。 |
| 手柄分配 | 主机进程有 4 个槽位，按会话和控制端本地手柄编号分配。摇杆回中或松开按键保留绑定，显式重置或断开后释放。首次写入失败立即归还槽位，受影响的会话在重置手柄后可以重试。Windows 使用 ViGEmBus，Linux 使用 uinput，macOS 使用通用虚拟 HID 或主机主动开启的键鼠映射。 |
| 手柄震动 | 主机仅向当前绑定的会话返回 `gp.rumble`。`i` 为控制端本地编号，`large` 和 `small` 为 0–255 的双马达强度，双零立即停止。运行时约每 250 毫秒刷新，控制端约 800 毫秒未收到续期则停止。Windows 查看器按启动代次校验超时回调。Windows 主机使用 ViGEmBus。Linux 需要 `/dev/uinput` 读写权限和 `FF_RUMBLE`，不满足震动条件时可退回只写输入。 |
| macOS 手柄 | 构建缺少虚拟手柄授权且映射关闭时，「本机被控 → 手柄映射为键鼠」显示提示。获授权的版本仅在程序向虚拟手柄写入 HID Haptics 双马达输出报告时回传震动，普通游戏不保证支持。键鼠映射仅提供输入。详见[手柄输入与震动](user-guide.md#手柄输入与震动)。 |
| 手柄释放 | 控制端通过可靠通道发送 `gamepad.reset`，`gamepad_seq` 与状态帧共用非零序号。被控端按槽位忽略重复、迟到和零序号消息。实时帧重试沿用原序号，恢复中转时按中转会话的序号重发仍按住的状态。 |
| 文件分块 | 可靠通道上用 `0x01` 表示上传、`0x02` 表示下载，随后为 1 字节 ID 长度、对应的 UTF-8 ID、4 字节大端分块序号及原始数据。每块 32 KiB，末块按剩余长度发送。WS 中转在整个载荷前加控制通道标识 `0x03`。 |
| 文件校验 | `file.start` 和 `fs.file.start` 提供总大小、剩余块数、续传偏移及完整文件的 SHA-256。续传偏移按块对齐，分块序号从零重新开始。接收端校验总长度与摘要后才保存。 |

## 1. 背景与现状分析

XDesk 支持 QUIC 直连、WebRTC（P2P/TURN）和 WS 单端口中转。下文记录设计背景和后续优化计划。

### 1.1 已有可复用基础

| 能力 | 源码位置 | 当前实现与复用价值 |
| --- | --- | --- |
| ICE 配置缓存 | `server/internal/hostagent/ice_cache.go` | 被控端每 5 分钟后台刷新，合法空列表也可缓存。缓存满 10 分钟或内置 TURN 凭据提前过期会触发刷新。刷新失败时过滤失效的 TURN 条目，保留 STUN。QUIC 应答无需等待刷新 |
| QUIC 双栈候选与过滤 | `server/internal/qstream/qstream.go` | 保留私网 IPv4、IPv6 ULA 和全局 IPv6，发现地址和拨号时均过滤 `198.18.0.0/15` |
| 关键帧完整性校验 | `server/internal/hostagent/native_gpu.go` | `decoderReady()` 已检查 H.264（SPS/PPS/IDR）与 H.265（VPS/SPS/PPS/IRAP），可提取至公共媒体包 |
| 渲染确认与断流恢复 | `server/internal/viewer/video_watch.go` | 已有 `VideoPresented()` 渲染确认与关键帧/采集重启恢复机制 |
| WS 退避探测 | `server/internal/viewer/native_handover.go` | `probeNativeDirect()` 在保留中转的同时建立候选连接，失败后从 8 秒开始指数退避，最长 128 秒 |
| 硬件编码共享池 | `server/internal/hostagent/capture_pool.go` | 已有 `gpuPool` / `gpuGroup` / `gpuSubscriber` 跨会话共享输出基础 |
| WS 心跳保活 | `server/internal/relay/ws_relay.go` | 已有心跳机制，可直接支撑空连接热备 |
| TURN 临时凭证 | `server/internal/relay/turn.go` | 内置凭证绑定登录会话，有效期取 12 小时和登录凭据剩余寿命中的较短值。会话吊销后，已签发凭证的分配和续期请求会被拒绝 |
| 桌面 WS Relay 授权 | `server/internal/signaling/desktop_relay.go`、`server/internal/relay/ws_relay.go` | 会话归属和路由在同一临界区登记。关闭被控权限、替换被控端信令连接或结束会话时关闭对应中继 |

### 1.2 当前探测边界

- QUIC 的 STUN 探测并发执行，共享 300 ms 截止时间。被控端复用同一轮 ICE 配置请求，后台 WebRTC 探测在冷缓存下最多等待 250 ms，前台保留 1.5 秒。原生查看器后台获取 ICE 配置最多等待 1 秒。
- Go 客户端读取 `/api/ice` 的响应上限为 256 KiB。QUIC 的 UDP 探测会将 `stun:host:port` 和 `stun://host:port` 提取为相同的探测地址。
- 自动模式已有 WS 保底时，只为后台 WebRTC 候选配置 STUN，避免分配无法接管的 TURN 线路。前台 WebRTC 和手动 TURN 保留原配置。
- QUIC 由被控端监听、控制端拨号。双端 NAT、UDP 受限或入站防火墙仍可能影响直连。自动模式会继续尝试 WebRTC P2P，直连均不可用时维持 WS。
- 桌面被控端只有在 `quic.answer` 写入信令后才进入最多 8 秒的握手等待。写入失败时，主机立即关掉该次探测的 QUIC 传输和 UDP 监听。
- 桌面被控端按当前采集代次发布 `stream.state`，串行发送控制消息时会释放采集状态锁。切换显示器时，主机复用一次枚举取得的刷新率和显示器列表。
- 前台采集修改帧率偏好时，主机在采集状态锁外查询刷新率。查询期间发生切屏或采集重启时，会按当前显示器和采集代次重新判断。
- 原生 Viewer 根据 `apt` 保留与可解码视频载荷关联的 RTX，并保留 SDP 提议中的附加参数。参见 [RFC 4588 §8](https://www.rfc-editor.org/rfc/rfc4588.html#section-8)。
- 明确选择 WS、副屏或托管输出时保留现有线路。主屏暂时忙于输入或文件传输时延后切换，操作结束后恢复探测。下文的双端协同打洞等内容属于后续设计。

---

## 2. 设计目标与核心原则

### 2.1 优先级排序

对于远程桌面场景，本方案确立以下优化优先级：

> **连接可靠性 > 首帧速度 > 操作连续性 > 直连成功率 > 中转成本**

### 2.2 五大核心设计决定

1. **单编码、单解码、单路持续媒体传输**：任何时刻仅一条活动通道持续传输音视频，避免双份编码、GPU 占用翻倍及双发媒体打爆家宽上行带宽。
2. **多通道并存、单一活动通道**：同一桌面会话下允许 `Active`（主通道）、`Probing`（后台探测通道）、`Standby`（热备通道）并存，严格保证**单一媒体发送权**、**单一输入控制权**与**候选通道独立生命周期**（候选失败绝不影响正在使用的通道）。
3. **历史记忆 + 传输进度驱动的动态 WS 拉起**：按设备与网络环境历史记录动态决定启动 WS 中转的时机，同时保留独立的**首帧最终超时保护**。
4. **原生端完整关键帧切源 + 渲染确认；Web 端双表面切换**：原生端共用单解码器，在收到新链路完整可解码关键帧（`decoderReady()`）时原子切源并递增 `generation` 防止异步解码旧帧污染，随后由 `VideoPresented()` 确认切换成功；Web 端保持 `<canvas>` 与 `<video>` 叠层，待 `<video>` 首帧渲染后再隐藏 `<canvas>`。
5. **WS 空连接热备与质量回退**：切换至 P2P 后立即停发 WS 媒体流，仅保留空 WS 连接（靠现有心跳保活）进入 5~8 秒观察期；确认高码率下链路稳定后关闭 WS，若触发运营商 UDP QoS 严重丢包或断流则快速回退。

### 2.3 国内家宽友好约束

- **优先打通 IPv6 双端顶洞**：国内家宽与 4G/5G 普遍具备公网 IPv6，但光猫常开启入站状态防火墙；通过双端同时发包顶开防火墙，可绕过 IPv4 CGNAT 实现高概率直连。
- **不误杀组网 VPN 网卡**：仅过滤明确无效的代理 Fake IP（`198.18.0.0/15`），保留 Tailscale、ZeroTier、WireGuard、企业 VPN 网卡，并支持后续配置自定义过滤规则。
- **严控发包量与网关修改**：不默认开启高频随机端口扫洞（避免打满光猫 NAT 会话表或触发运营商异常 UDP 风控）；UPnP/NAT-PMP/PCP 作为用户显式可选能力，且必须比对 STUN 公网 IP，检测到 CGNAT/双层 NAT 时跳过。

---

## 3. 目标架构设计

### 3.1 会话与传输通道解耦（P2a）

将当前耦合在 `peerSlot` / `peerSession` 中的生命周期拆分为两层：

```text
                       Agent
                         │
                   DesktopSession
                         │
            ┌────────────┴────────────┐
            │                         │
     Capture / Encoder         TransportManager
            │                         │
            │                ┌────────┼────────┐
            │                │        │        │
            └── 单份编码输出 ─→ QUIC   WebRTC   WS Relay
                             (Active / Probing / Standby)
```

- **与现有 `gpuPool` 的边界**：`capture_pool.go` 中的 `gpuPool` 继续负责**跨会话**的硬件编码共享；同一 `DesktopSession` 内部的多通道升级直接复用当前会话的单一编码输出，避免因 `gpuProfile` 包含 `kbps` 字段而为中转/直连分别拉起两组编码器。
- **切换期间参数约束**：

| 参数 | 通道切换期间策略 |
| --- | --- |
| Codec（H.264 / H.265 / AV1） | WebRTC 通过 SDP 协商。WS 和 QUIC 可在完整关键帧处变更编码，HDR10 需两端支持 HEVC Main10 |
| Profile / 色度格式 | 保持兼容，不跨通道变更 |
| 分辨率 / 显示器 | 保持不变 |
| 码率 | 直连探测复用主线路已确认的编码档位。VideoToolbox、MFT 和支持动态设置的 Wayland GStreamer 直接更新目标。FFmpeg 按采集源和系统负载选取并行预热或串行重开 |
| 音频编码 | 保持一致（Opus），注意时间戳连续性 |

- **输入控制权与状态隔离**：
  - 同一时刻仅 `Active` 通道向主机注入键鼠与剪贴板事件。
  - 切换瞬间需妥善处理按键按住状态、鼠标拖拽连贯性与剪贴板去重；旧通道延迟到达的控制包依据 `generation` 丢弃，不得覆盖新通道状态。

### 3.2 动态 WS 拉起策略（P2b）

结合「设备 + 当前网络环境」的历史连接记忆与实时建连进度，设定初始实验阈值：

| 历史连接情况 | WS 中转启动等待 | 说明 |
| --- | ---: | --- |
| 用户强制 WS | `0ms` | 直接走 WS |
| 上次仅 WS 成功 | `300~500ms` | 尽快出首帧，后台继续探测直连 |
| 首次连接 / 网络切换 | `600ms` | 平衡首帧速度与中转突发负载 |
| 上次 WebRTC 直连成功 | `1000ms` | 避免跨网 P2P 在 700~900ms 连通时触发假回退 |
| 上次 QUIC 直连成功 | `1000~1200ms` | 给双端打洞与握手留足窗口 |
| 直连明确失败 | `0ms`（立即） | 收到明确错误后不再死等 |

- **进度延长与最终兜底**：若达到等待阈值时直连已进入 DTLS 握手或媒体接收阶段，可适度延后启动 WS；但无论 ICE/DTLS 状态如何，始终保留**独立的首帧最终超时保护**，防止 ICE Connected 后 DTLS 失败、编码器冷启失败或解码不出图导致卡死。

### 3.3 原生端无感升级与 WS 热备时序（P2b）

```text
旧 WS（Active）          新 P2P（Probing）
  │ 持续媒体传输            │ 后台建连 + 连通性检查
  │                         ▼
  │                       控制通道就绪，请求关键帧
  │                         ▼
  │                       收到完整可解码关键帧（decoderReady）
  ▼                         │
停止接收旧源视频             │
清理待解码队列               │
  │                         ▼
  │                       generation++，原子切源，送入新关键帧
  │                         ▼
  │                       VideoPresented() 确认渲染成功，切换输入控制权
  ▼                         │
进入 Standby（仅心跳保活）    │ 持续媒体传输（观察期 5~8s）
  │                         ├─ 稳定 → 关闭旧 WS，热调码率至直连上限
  │                         └─ 严重丢包/断流 → 复用热备 WS，请求关键帧快速回退
```

### 3.4 QUIC 同端口复用与双端连通（P3）

- **复用 `quic-go` 原生能力**：先将 `quic-go` 从 `v0.48.2` 升级至最新稳定版并完成回归，直接使用 `Transport.ReadNonQUICPacket()` 与 `Transport.WriteTo()` 在同一 UDP Socket 上复用打洞包与 QUIC 连接，保留内核 GSO/ECN 优化。
- **非 QUIC 包解复用与安全隔离**：
  - 遵循 `quic-go` 分类规则（首字节最高两位为 `00` 进入 `ReadNonQUICPacket`）。
  - 统一使用符合 RFC 8489 的 STUN 格式承载地址发现与对端连通性检查，按 Transaction ID 与消息鉴权属性（`USERNAME` / `MESSAGE-INTEGRITY`）区分事务，**探测凭证与正式会话 `sessionToken` 严格分离**。
- **双栈候选交换与同步探测**：扩展 `quic.offer` / `quic.answer` 双向交换 LAN IPv4、全局 IPv6 与 STUN 公网 IPv4 候选，结合信令 RTT 估算实现双端同步发包打洞。

---

## 4. 分阶段实施路线

| 阶段 | 核心工作内容 | 主要涉及文件 | 预估工作量 | 风险 |
| --- | --- | --- | ---: | --- |
| **P0** | 首帧分阶段埋点（`T0` 点击 → `T1` 信令 → `T2` ICE → `T3` QUIC Answer → `T4` 通道就绪 → `T5` 首关键帧 → `T6` 首帧渲染 → `T7` 后台升级）、直连率与中转流量基线 | `viewer/session_*.go`、`hostagent/agent_transport.go`、`web/src/hooks/useStreamConnection.ts` | 0.5~1 天 | 低 |
| **P1** | ICE 异步长缓存（内置 1~2h，外部凭证遵循实际有效期）+ 控制端预缓存；`qstream.go` STUN 改为并发探测 + 统一总预算（250~300ms）；Pion 增加 `198.18.0.0/15` Fake IP 过滤；显式配置 `max-bundle` 与 `RTCPMuxPolicy: require` | `hostagent/ice_cache.go`、`qstream/qstream.go`、`hostagent/agent_transport.go`、`viewer/session_webrtc.go`、`useStreamConnection.ts` | 1~2 天 | 低 |
| **P2a** | 拆分 `DesktopSession` 与 `TransportManager`；解除 `reservePeer()` 单槽位覆盖，实现候选通道独立生命周期；统一会话内 Codec 与单份编码输出复用（避开 `gpuProfile` 按 `kbps` 重复建组） | `hostagent/peer.go`、`hostagent/agent_transport.go`、`hostagent/capture_pool.go`、`viewer/session_transport.go` | 3~5 天 | 高 |
| **P2b** | 动态 WS 拉起策略（设备+网络环境记忆 + 首帧最终超时）；提取 `decoderReady()` 至公共包实现原生端 IDR 原子切源 + `generation` + `VideoPresented()` 确认；WS 空连接热备（5~8s 观察期）与劣质自动回退 | `viewer/session_transport.go`、`viewer/session_abr.go`、`viewer/video_watch.go`、`hostagent/native_gpu.go` | 3~5 天 | 高 |
| **P2c** | Web 端 `<canvas>` 与 `<video>` 双渲染表面叠加无感升级、DataChannel 输入无缝切换与 WS 延迟释放 | `web/src/hooks/useStreamConnection.ts` | 2~3 天 | 中 |
| **P3a** | 升级 `quic-go` 版本，完成 QUIC 建连、弱网恢复与跨平台兼容性回归 | `server/go.mod`、`server/internal/qstream/*` | 1~2 天 | 中 |
| **P3b** | 基于 `ReadNonQUICPacket` / `WriteTo` 实现 UDP 同端口复用、双栈候选交换、RTT 同步标准双端连通性检查（重点打通家宽 IPv6 与 IPv4 Cone NAT）与网络切换恢复 | `server/internal/qstream/*`、`hostagent/agent_transport.go`、`viewer/session_transport.go` | 4~7 天 | 中高 |
| **P3c** | 基于 P0 实测数据评估额外 NAT 兼容能力（线性端口预测独立实验开关、用户显式可选 UPnP/NAT-PMP/PCP + CGNAT 校验） | `server/internal/qstream/*`、客户端设置项 | 按需 | 低 |
| **P4** | 内置 TURN 补齐 IPv6 双栈、`TCP/3478` 与 `TLS/443`（入口 SNI/ALPN 分流，家宽自建支持自定义高位端口与精简端口段）；按需补充 Pion ICE-TCP | `server/internal/relay/turn.go`、服务端入口路由 | 按需 | 中 |

> 注：以上为研发工时粗估，跨平台（macOS/Windows/Web）与真实复杂网络（家宽/CGNAT/5G/企业网）回归测试需额外排期。

---

## 5. 验收目标与风险控制

### 5.1 建议验收指标（以 P0 基线数据校准）

| 指标 | 目标值 |
| --- | ---: |
| 局域网首帧渲染耗时（P50） | ≤ 500ms |
| 跨网首帧渲染耗时（P50） | ≤ 1.5s |
| 跨网首帧渲染耗时（P95） | ≤ 3.0s |
| 可直连环境后台无感升级耗时 | ≤ 8.0s |
| 通道切换用户可感知黑屏次数 | 0 次 |
| 后台候选通道失败导致当前连接中断次数 | 0 次 |
| 切换期间重复键鼠输入 / 卡键次数 | 0 次 |

### 5.2 关键风险与兜底措施

1. **异步硬解旧帧回调污染新状态**：视频帧管线强制携带递增 `generation`，旧代次回调直接丢弃。
2. **中转与直连来回震荡（乒乓切换）**：从 P2P 因弱网回退至 WS 后，当前会话内拉长直连重试冷却时间（按连续失败次数指数退避），避免频繁切换。
3. **重开编码器时的画面停顿**　FFmpeg 预热期间旧画面继续输出，首个独立关键帧到达后重新检查显示器、线路和目标码率。遇到资源不足或驱动限制时，回退到单进程重开。详见[串流恢复对照测试](stream-recovery.md)。
4. **首帧埋点先行**：在 P0 基线数据采集完成前，不拍脑袋调整超时常量或引入高复杂度穿透策略（如生日悖论探测）。
