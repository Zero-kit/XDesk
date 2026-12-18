# XDesk

开源、自建、低延迟的轻量级远程桌面与游戏串流系统：

- **服务端（`xdesk-server`）**：Go 单二进制，内置 React Web 控制端、纯 Go SQLite 存储（`./data/xdesk.db`）以及与 HTTP 共用同端口的内置 STUN/TURN 中继（`TCP+UDP :8080`）。
- **桌面端（`XDesk`）**：Tauri v2 统一客户端，内嵌零外部依赖的原生被控服务 `xdesk-host`（macOS ScreenCaptureKit + VideoToolbox + AudioToolbox + CGVirtualDisplay；Windows DXGI + Media Foundation MFT + WASAPI + SendInput；Linux X11 FFmpeg + xdotool + PulseAudio），支持三端开机自启与内置版本更新检查。
- **核心特性**：
  - **智能传输与状态可视**：设备卡片展示并支持一键复制局域网 IP；串流状态栏直观显示连接方式（`局域网直连` / `P2P 直连` / `TURN 中转` / `WS 中转`）与对端 IP。
  - **网络自适应码率（ABR）**：默认开启，持续丢包或高延迟时自动降档（`原画 → 均衡 → 省流`），网络恢复稳定后自动回升至设定上限。
  - **游戏与办公输入体验**：3D 视角智能鼠标自动切换、远端真实光标图标同步、跨平台 `Cmd / Ctrl` 互换（`自动` / `互换` / `不互换`）以及 AV1 硬编试验（WS 中继生效）。
  - **自动双向剪贴板**：三端被控端支持文本与图片（PNG），切回窗口或 `Cmd/Ctrl+V` 自动同步，无需手动点击按钮。

---

## 1. 公网 VPS 快速部署（Docker Compose）

在仓库根目录准备环境变量或直接启动：

```bash
export XDESK_JWT_SECRET="$(openssl rand -hex 32)"
docker compose up -d --build
```

也可以直接拉取 CI 构建的多架构镜像 `ghcr.io/zero-kit/xdesk-server:latest`（在 [docker-compose.yml](docker-compose.yml) 中取消 `image:` 行注释即可）。

默认监听端口：
- `TCP 8080`：Web 控制端、API、WebSocket 信令
- `UDP 8080`：内置 STUN / TURN 入口（与 HTTP 共用同一端口号）
- `UDP 49152-49252`：TURN 中继转发端口段

> 无需配置 `XDESK_PUBLIC_IP`。STUN / TURN 地址和内置中继 IP 会自动跟随客户端连入的服务器地址与端口。

### 自定义宿主机端口（例如改用 `18080`）

只要外部 TCP 与 UDP 使用相同端口号，依然免配置：

```bash
XDESK_PORT=18080 XDESK_JWT_SECRET="your-secret" docker compose up -d --build
```

客户端访问 `http://<你的VPS_IP>:18080` 时，服务端会自动下发 `stun:<你的VPS_IP>:18080` 与 `turn:<你的VPS_IP>:18080`。

### 套用 Nginx / Caddy HTTPS（`443`）反向代理

由于 HTTP 反代不转发 UDP 流量：
1. 将域名反代到 `http://127.0.0.1:8080`（需开启 WebSocket `Upgrade` / `Connection` 与 `X-Forwarded-Host` 透传）。
2. 防火墙放行 `UDP 8080`（或宿主机映射的外部 UDP 端口）及 `UDP 49152-49252`。
3. 首个注册账号为管理员，登录 Web 或桌面端进入「账号与安全 → 服务端全局配置 → STUN / TURN 内置中继 → 高级配置」，将「对外 STUN / TURN 端口」设为宿主机开放的 UDP 端口（如 `8080`）即可实时下发给全端。

### 通过 frp 单 TCP 端口穿透部署（无需映射任何 UDP 端口）

如果 `xdesk-server` 跑在内网并通过 `frp` 穿透到公网，`frpc.toml` **只需映射 1 个 TCP 端口**：

```toml
[[proxies]]
name = "xdesk"
type = "tcp"
localIP = "127.0.0.1"
localPort = 8080
remotePort = 8080
```

- **P2P 直连**：自动通过内置公共 STUN 完成打洞，依然享受 WebRTC UDP 最低延迟。
- **P2P 失败兜底**：遇到对称 NAT 或禁 UDP 网络时，自动在 5 秒内无缝降级为同端口 `/ws/relay` 高性能中继（控制端采用浏览器原生 WebCodecs 硬件解码，键鼠高优先发送 + 拥塞自动丢旧帧）。

### Linux VPS 极简网络模式

如果不改映射端口、希望容器直接使用宿主机网络，可在 [docker-compose.yml](docker-compose.yml) 中注释掉 `ports:` 并启用 `network_mode: host`。

---

## 2. 二进制直接部署（无 Docker）

```bash
cd web && npm ci && npm run build
cd ../server && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o ../bin/xdesk-server-linux-amd64 ./cmd/xdesk-server
```

上传单个二进制至 VPS 后运行（首次注册的账号自动成为管理员）：

```bash
XDESK_JWT_SECRET="your-secret" ./xdesk-server-linux-amd64
```

可选环境变量：
- `XDESK_ADDR`：监听地址（默认 `:8080`）
- `XDESK_DB_PATH`：SQLite 数据库路径（默认 `./data/xdesk.db`）
- `XDESK_TURN_PORT`：单独指定内置 STUN/TURN 监听 UDP 端口（默认跟随 `XDESK_ADDR` 端口）
- `XDESK_TURN_PUBLIC_PORT`：对外下发的 STUN/TURN 端口覆盖（反代/端口转发场景使用）
- `XDESK_TURN_MIN_PORT` / `XDESK_TURN_MAX_PORT`：TURN 中继 UDP 端口段（默认 `49152`–`49252`）
- `XDESK_PUBLIC_HOST`：DDNS 动态域名（每 5 分钟自动解析刷新 TURN 中继公网 IP）
- `XDESK_PUBLIC_IP`：手动指定 TURN 静态公网 IP（多网卡/特殊 NAT 兜底）

---

## 3. 桌面客户端构建

### macOS 本地构建与安装

```bash
./scripts/build-macos-app.sh
```

脚本会编译前端、原生 `xdesk-host` 与 Tauri 应用，并在 `bin/XDesk.app` 生成可执行安装包（检测到本机证书 `"XDesk Local Dev"` 时自动签名）。

### 串流与剪贴板排查

- 主控端在「串流与输入」设置新连接的画质、网络自适应码率（ABR）与帧率上限。省流、均衡、原画的目标码率分别为 5、15、35 Mbps。开启 ABR 后，持续丢包（`>= 4%`）或高延迟（`>= 160ms`）会自动降档，网络稳定后自动恢复至设定画质上限。主机刷新率会限制最高帧率。
- Web 串流页展开左下角统计面板，Mac 原生控制端查看顶部状态栏，可确认当前连接方式（`局域网直连` / `P2P 直连` / `TURN 中转` / `WS 中转`）、对端 IP、ABR 状态及实时指标。采集 FPS 统计原生采集到的桌面更新，不含静止补帧；发送 FPS 统计成功交付传输层的视频帧；控制端 FPS 在 Mac 统计收到的完整帧，在 Web 统计解码帧。无法单独测量采集 FPS 的 FFmpeg 路径不显示该项。
- Mac 的 RTT 通过控制通道往返测量，音频丢包率按序号缺口计算。WebRTC 网页显示候选连接 RTT 和视频包丢失比例。它们都不能用于直接推断端到端画面延迟。Mac 的「播放中」表示近期收到音频引擎播放完成回调，静音数据也可能触发回调。
- 检查静态降帧时，请同时升级被控端。打开无动画的静态图片，停止鼠标操作并等待几秒，查看实时 FPS。Windows 和 Mac 原生路径静止时目标约为 1 FPS，Windows 的 FFmpeg 硬编路径完全静止时可能为 0 FPS。时钟、光标闪烁和通知都能触发新帧。移动窗口时帧率应恢复。
- 工具栏按主机发出首帧后的回报选择画质和帧率上限。旧版主机无法确认时不选中。Mac 可悬停查看编码路径和目标码率。实时视频码率只统计视频负载，实际网络流量还包括音频、协议和重传开销。
- Windows 本机被控设置中的「视频编码偏好」可以优先尝试 AMD AMF、NVIDIA NVENC 或 Intel QSV。自动模式优先复用本进程成功输出过视频的编码器。双显卡设备上，显示适配器与实际编码器可能不同。查看 `%APPDATA%\.xdesk\host.log` 中的 `[capture] active pipeline=` 确认本次路径。
- Windows 自动模式优先使用所选显示器所在 GPU 的 DXGI 采集、D3D11 视频处理和异步 Hardware MFT 编码。按显卡 LUID 枚举，优先使用协商的 HEVC 或 H.264（AV1 硬编可在 WS 中继路径中作为试验项启用）。仅在首个可解码关键帧发出后确认路径。原生路径不可用时尝试 FFmpeg 硬编（需要支持 ddagrab 和 -stats_mux_pre 的新版 ffmpeg.exe），全部失败时停止视频并提示，不自动切换 CPU。Linux X11 仍使用软件编码。
- Mac 原生控制端使用 AVAudioEngine 播放 Opus 解码后的双声道音频。工具栏声音按钮只改变当前会话，初始值来自「串流与输入」中的「默认开启远端声音」。QUIC 音频需要两端都支持音频数据报。Mac 被控端需要 macOS 13 或以上及系统录屏与音频权限。
- Windows、Linux 桌面控制端和浏览器共用 Web 播放器。浏览器拦截自动播放时请点击声音按钮。中继模式需要 WebCodecs Opus 解码能力。Linux 被控端通过 FFmpeg 读取 PulseAudio 默认播放设备的监听源，未配置输出监听源时不会改用麦克风。
- Windows「仅原生硬编」模式（独立 Host 设置 `XDESK_NATIVE_ONLY=1` 或 `XDESK_DISABLE_FFMPEG_HW=1`）禁用视频的 FFmpeg 回退。两种模式均使用 WASAPI 回环采集默认播放设备的系统声音，在进程内编码为 48 kHz 双声道 Opus，供 QUIC、WebRTC 和 Web 中继播放。检查 host.log 的 `[capture] DXGI` 行确认显卡和 LUID，`Hardware MFT ... first frame` 代表原生编码成功。若出现 `trying FFmpeg GPU encoders`，查看前一条失败原因和 HRESULT，并在控制端确认最终编码路径。
- 在 Windows 桌面会话中运行 `xdesk-gpu-check.exe` 可单独测试原生链路。也可以从 server 目录执行 `go run ./cmd/xdesk-gpu-check`。默认运行 15 秒，前半段保持桌面静止，后半段拖动窗口。结束后按秒打印已编码的帧数和视频码率，不保存或发送画面。加 `-hevc` 优先尝试 HEVC，检查实际使用的编码格式。该视频测试不包含网络开销、解码或端到端延迟。
- 播放音乐时运行 `xdesk-gpu-check.exe -audio` 可单独验证 WASAPI 采集和 Opus 编解码，不录屏、不保存音频、不联网。检查解码后的峰值和包数。若无声音，请确认应用使用默认播放设备，并查找 host.log 中的 `[audio] WASAPI` 日志。
- 剪贴板：macOS / Windows / Linux 三端被控端均支持 **文本 + 图片（PNG，上限 4 MiB）** 同步（macOS 采用原生 `NSPasteboard.changeCount`，Windows 采用 Win32 原生 API，Linux 使用 `wl-clipboard` 或 `xclip`）。控制端切回窗口或按 `Cmd/Ctrl+V` 时自动同步（macOS 原生串流窗口当前自动同步文本，Windows / Linux 桌面端与浏览器支持文本 + 图片）。纯浏览器通过普通 HTTP 访问时受剪贴板权限限制，可按 `Ctrl/Cmd+V` 发送本地内容，或点击顶部「粘贴远端文本」接收。

### 串流重连与多会话排查

建议同步升级服务端、被控端和控制端。服务端负责信令和中继连接替换，客户端负责重建连接。旧被控端未协商 QUIC 音频时，启用音频的原生控制端会尝试 WebRTC，声音仍需被控端支持。

- 用连接时间及日志中的 `session=` 关联两端记录。同一会话从 QUIC 切换到 WebRTC 或中继时可以沿用会话 ID，重新建连会生成新 ID。排查旧连接关闭时，检查新连接是否仍持续出帧。
- Windows 多屏可在两台控制端分别选择不同的显示器，核对指针位置、帧率上限和 `[capture] active` 日志，再断开其中一台。显示器选择和关键帧请求按会话独立处理，系统鼠标、键盘和剪贴板仍由同一桌面共享。
- 单个编码视频帧上限为 32 MiB。中继发送队列有容量限制，慢连接可能被断开。FFmpeg 备用路径请求关键帧时可能短暂重启编码进程。

Windows 原生硬编可在同一被控进程内共享相同显示器 ID、帧率、码率和编解码偏好的采集与编码。用日志 `[capture] shared MFT` 确认复用，设置 `XDESK_DISABLE_SHARED_GPU=1` 可以关闭。各控制端独立收发音频、输入和控制消息。FFmpeg 备用路径按会话运行。

Mac 原生窗口最小化或 Web 页面进入后台时，支持该功能的被控端将本次会话限制到最多 5 FPS。恢复后沿用之前的画质和帧率请求。流量显示统计本次观看接收的音视频数据，不包含协议头、信令或重传，不能用于核对运营商账单。

等待画面约 3 秒后请求关键帧，约 6 秒后请求重建采集，约 10 秒后触发重连。Windows FFmpeg 的 ddagrab 停止重复帧时允许静止桌面保持无视频包。已明确上报的采集错误会保留供排查。

被控时静音仅作用于本地音频输出，屏幕仍可见。Linux 需要支持 `get-default-sink` 的 pactl。正常断开最后一个会话时只撤销本次启用的静音。强制终止、设备切换或系统异常可能会影响恢复。排查时查找 `[audio] local mute` 和 `[audio] restore`。

在仓库根目录运行回归测试（Web 测试使用 Node.js 24）：

```bash
(cd server && go test -race -timeout=60s ./...)
node --test web/tests/*.mjs
```

### 服务端镜像与多平台二进制 CI

仓库内置 [.github/workflows/release-server.yml](.github/workflows/release-server.yml)：
- 手动运行 **Build & Publish XDesk Server**（或推送 `v*` 标签），可自动构建并发布多架构 Docker 镜像（`ghcr.io/zero-kit/xdesk-server:latest`，支持 `linux/amd64` + `linux/arm64`）与 4 平台单二进制产物（`linux-amd64` / `linux-arm64` / `darwin-arm64` / `windows-amd64.exe`）。

### Windows / Linux / macOS CI 打包

仓库已内置 [.github/workflows/build-client.yml](.github/workflows/build-client.yml)：
1. 将代码推送到你的私有或公开 GitHub 仓库。
2. 在 Actions 中运行 **Build XDesk Unified Client**，可选填入默认自建服务端地址（`server_url`，留空默认 `http://localhost:8080`）并选择目标平台（`windows` / `macos` / `linux` / `all`）。
3. 构建完成后从 Artifacts 下载安装包（内置 `xdesk-host` 零依赖即装即用）。

> **客户端如何配置服务端地址？**
> 1. **默认内置地址**：打包时由 `server_url` 写入（可通过 `Actions` 参数自定义）；
> 2. **运行时随时修改**：打开桌面客户端后，在登录界面顶部「服务端地址」右侧点击 **编辑（铅笔图标）**，输入你的 `http://IP:端口` 或 `https://域名` 并保存即可，无需重新编译安装包。
