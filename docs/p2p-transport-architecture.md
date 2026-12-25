# XDesk P2P 与传输层演进设计文档

> 状态：已实现 WS 优先与后台直连升级、链路回退和会话授权。物理网络、硬件编码与各平台表现以真机回归为准。
> 更新日期：2026-12-21
> 适用范围：`server/internal/viewer`、`server/internal/hostagent`、`server/internal/qstream`、`server/internal/relay`、`web/src/hooks/useStreamConnection.ts`

Web 使用中转建立首帧，并在后台探测 WebRTC。原生 Viewer 和 Android 在服务端及被控端均支持升级时，自动模式先连中转，再后台依次尝试 QUIC 和 WebRTC 直连。原生端收到包含参数集的 H.264 / H.265 关键帧后切源，并等待渲染回执，再启动约 6 秒的中转热备计时。热备期间被控端暂停中转媒体、拒绝中转输入。直连在此期间失效时恢复中转并请求关键帧，热备关闭后则重新连接中转。副屏、隐私屏、文件传输、近期输入等情况下延后切换。统一的 `DesktopSession`、编码器复用约束和逐帧渲染代际校验仍是下文的架构目标。

## 1. 背景与现状分析

XDesk 当前采用「QUIC 直连 → WebRTC（P2P/TURN）→ WS 单端口中转」的三级串行瀑布建连与硬超时回退机制。对照源码复核，项目已有较好的基础底座，但也存在明确的首帧耗时瓶颈与架构耦合问题。

### 1.1 已有可复用基础

| 能力 | 源码位置 | 当前实现与复用价值 |
| --- | --- | --- |
| ICE 配置缓存 | `server/internal/hostagent/ice_cache.go` | 被控端已有缓存（30s TTL），可直接扩展为长 TTL + 后台异步续期 |
| QUIC 双栈候选与过滤 | `server/internal/qstream/qstream.go` | 已收集全局公网 IPv6，已过滤代理 TUN `198.18.0.0/15` |
| 关键帧完整性校验 | `server/internal/hostagent/native_gpu.go` | `decoderReady()` 已检查 H.264（SPS/PPS/IDR）与 H.265（VPS/SPS/PPS/IRAP），可提取至公共媒体包 |
| 渲染确认与断流恢复 | `server/internal/viewer/video_watch.go` | 已有 `VideoPresented()` 渲染确认与关键帧/采集重启恢复机制 |
| WS 退避探测 | `server/internal/viewer/session_abr.go` | `maybeProbeDirectUpgrade()` 已有 60/180/600s 退避逻辑，可升级为无中断后台探测 |
| 硬件编码共享池 | `server/internal/hostagent/capture_pool.go` | 已有 `gpuPool` / `gpuGroup` / `gpuSubscriber` 跨会话共享输出基础 |
| WS 心跳保活 | `server/internal/relay/ws_relay.go` | 已有心跳机制，可直接支撑空连接热备 |
| TURN 临时凭证 | `server/internal/relay/turn.go` | 内置凭证绑定登录会话，有效期取 12 小时和登录凭据剩余寿命中的较短值。会话吊销后，已签发凭证的分配和续期请求会被拒绝 |
| 桌面 WS Relay 授权 | `server/internal/signaling/desktop_relay.go`、`server/internal/relay/ws_relay.go` | 通过实时信令确认会话、目标设备和对应登录。关闭被控权限或结束信令会话时关闭中继 |

### 1.2 核心痛点

1. **STUN 串行阻塞撞穿 QUIC 超时**：`qstream.go` 的 `DiscoverEndpoints` 逐个串行等待 STUN 响应（单个 350ms），而控制端 `session_transport.go` 给 `quic.answer` 仅留 700ms；两个 STUN 不通即可导致同局域网也错过 QUIC。
2. **建连关键路径同步拉取 ICE**：被控端 `ice_cache.go` 仅缓存 30s（远短于 12h 凭证寿命），控制端 `fallbackToWebRTC` 同步调用 `fetchICEServers()`，额外消耗建连 RTT。
3. **单槽位互斥阻碍多通道并存**：`hostagent/peer.go` 的 `reservePeer()` 按控制端 ID 覆盖旧槽位并立即 `cancel()` / `shutdown()`；`viewer/session_transport.go` 的 `startWSRelay()` 会直接关闭 `PeerConnection`。
4. **QUIC 缺乏双端同时打洞**：`handleQUICOffer` 仅为被控端单向 `Listen`、控制端单向 `Dial`，跨 NAT 场景（含开启 IPv6 入站防火墙的家宽光猫）几乎必败。
5. **切入中转后缺乏无感升级**：跨网抖动超过 5s 即回退 WS 中转，当前 `maybeProbeDirectUpgrade()` 触发的是全量重连，体验中断。
6. **Pion 侧未过滤代理 Fake IP**：`agent_transport.go` 与 `session_webrtc.go` 未过滤 `198.18.0.0/15`，开代理软件时易收集无效候选。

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
| Codec（H.264 / H.265） | 会话建连时按双方共同能力锁定；用户主动修改时允许重协商 |
| Profile / 色度格式 | 保持兼容，不跨通道变更 |
| 分辨率 / 显示器 | 保持不变 |
| 码率 | 支持热调的硬件管线（ScreenCaptureKit+VideoToolbox / DXGI+Hardware MFT）通过 `pushHotBitrate` 动态调整；FFmpeg CLI 等不支持热调的路径允许受控恢复 |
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
2. **中转与直连来回震荡（乒乓切换）**：从 P2P 因弱网回退至 WS 后，当前会话内拉长直连重试冷却时间（沿用并优化 60/180/600s 退避），避免频繁切换。
3. **非热调编码管线切换卡顿**：对 FFmpeg CLI 等不支持 `supportsHotBitrate` 的管线，在文档与日志中明确标注为受控恢复路径，不强行假设零停顿。
4. **首帧埋点先行**：在 P0 基线数据采集完成前，不拍脑袋调整超时常量或引入高复杂度穿透策略（如生日悖论探测）。
