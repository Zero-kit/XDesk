<div align="center">

<img src="client/src-tauri/icons/128x128.png" width="88" height="88" alt="XDesk" />

# XDesk

**开源、自建、低延迟的跨平台远程桌面与游戏串流系统**

`macOS` · `Windows` · `Linux` · `Web` · [`AGPL-3.0`](LICENSE) · `Docker: ghcr.io/zero-kit/xdesk-server`

[核心特性](#核心特性) · [平台支持](#平台与硬件支持) · [快速部署](#快速部署) · [架构概览](#架构概览) · [本地构建](#本地构建) · [排查指南](#排查指南)

</div>

---

## 核心特性

- **三端原生高性能 Viewer + 零安装网页端**
  macOS（VideoToolbox + Cocoa）、Windows（MediaFoundation 硬解 + D3D11 NV12 Shader + WASAPI）、Linux（FFmpeg VA-API/NVDEC + SDL2）全部提供原生硬解串流窗口；同时内置浏览器 WebCodecs 控制端，打开网页即可远控。
- **多路径智能传输与实时切换**
  自动按 `局域网 / QUIC 直连 → WebRTC P2P → 内置 TURN 中继 → 单端口 WS 中转` 优选建连；支持在设置页与串流页实时切换连接模式，中继场景自动限速省流，并支持后台无感探测 UDP 恢复后自动回切直连。
- **全系显卡硬编硬解与网络自适应码率（ABR）**
  完整覆盖 Apple VideoToolbox、NVIDIA NVENC、AMD AMF、Intel QSV，支持 H.264 / H.265 / AV1（QUIC & WS 中转试验）；持续丢包或高延迟时自动平滑降档（`原画 → 均衡 → 省流`），网络恢复后自动回升。
- **游戏与办公级输入体验**
  原生 Raw Input 1:1 追踪、3D 视角智能鼠标自动锁定/解锁、远端真实光标同步、跨平台 `Cmd / Ctrl` 自动互换、多显示器切换、双向剪贴板（文本 + PNG 图片）、Web 移动端触控手势与虚拟快捷键栏，以及双向麦克风音频透传。
- **双栏文件传输与断点续传**
  Windows（Tauri 无边框独立窗口）与 macOS（原生 `WKWebView` 窗口）内置双栏文件传输管理器，支持拖拽互传、文件夹自动打包 ZIP、传输队列取消/重试、断点续传与端到端 SHA-256 校验（单文件上限 512 MB）。
- **全端统一性能监控、隐私黑屏与审计日志**
  Windows / macOS / Linux / Web 四端统一 shadcn 风格实时性能监控卡片（帧率、延迟、码率、分辨率、丢帧与 30 秒 FPS 趋势图，支持 `Ctrl/Cmd+Shift+I` 呼出）、全端 Light/Dark/System 主题同步与全局窗口位置记忆；支持 Windows（`WDA_EXCLUDEFROMCAPTURE` 穿透遮罩）/ macOS（CoreGraphics Gamma LUT）/ Linux X11（`xrandr`）无感隐私黑屏（物理屏变黑且不阻断远控）与独立审计日志页。
- **极简自建、单容器开箱即用**
  服务端为纯 Go 单二进制，内嵌 Web 控制端、SQLite 数据库及与 HTTP 共用同端口的内置 STUN/TURN 中继；即使仅映射 1 个 TCP 端口（如 frp 穿透），也能自动降级为单端口 WS 中转稳定可用。

---

## 平台与硬件支持

| 平台 | 控制端（Viewer） | 被控端（Host） | 视频硬编 / 硬解 | 音频 | 剪贴板 |
| --- | --- | --- | --- | --- | --- |
| **macOS** | 原生 Cocoa + VideoToolbox | ScreenCaptureKit + VideoToolbox | H.264 / H.265 | CoreAudio AudioQueue (Opus) | 文本 + 图片 |
| **Windows** | 原生 Win32 + D3D11 + MediaFoundation | DXGI + Hardware MFT / FFmpeg 硬编 | H.264 / H.265 / AV1（A / N / I 三卡） | WASAPI 回环与播放 (Opus) | 文本 + 图片 |
| **Linux** | 原生 SDL2 + FFmpeg | X11 / Wayland (PipeWire) + FFmpeg | VA-API / NVDEC 硬解（自动回退软解） | PulseAudio / SDL2 (Opus) | 文本 + 图片 |
| **Web 浏览器** | WebRTC + WebCodecs | — | H.264 / H.265 / AV1（依赖浏览器） | WebRTC / WebCodecs Opus | 文本 + 图片 |

---

## 快速部署

### 方式一：Docker Compose（推荐）

直接使用预构建多架构镜像（`linux/amd64` + `linux/arm64`）或源码构建：

```bash
export XDESK_JWT_SECRET="$(openssl rand -hex 32)"
docker compose up -d --build
```

> 也可以在 [docker-compose.yml](docker-compose.yml) 中取消 `image: ghcr.io/zero-kit/xdesk-server:latest` 注释直接拉取镜像。首次注册的账号自动成为管理员。

**默认端口说明：**

| 端口 | 协议 | 用途 |
| --- | --- | --- |
| `8080` | TCP | Web 控制端、REST API、WebSocket 信令与单端口中转（`/ws/relay`） |
| `8080` | UDP | 内置 STUN / TURN 入口（与 HTTP 共用同端口） |
| `49152-49252` | UDP | TURN 中继媒体转发端口段 |

<details>
<summary><b>自定义端口（如 18080）、HTTPS 反向代理、frp 单端口穿透与宿主机网络</b></summary>

#### 自定义宿主机端口（例如改用 `18080`）

只要外部 TCP 与 UDP 使用相同端口号，服务端会自动下发 `stun:<HOST>:18080` 与 `turn:<HOST>:18080`：

```bash
XDESK_PORT=18080 XDESK_PUBLIC_HOST="your.domain.com" XDESK_JWT_SECRET="your-secret" docker compose up -d --build
```

#### 套用 Nginx / Caddy HTTPS（`443`）反向代理

由于 HTTP 反代不转发 UDP 流量：
1. 将域名反代到 `http://127.0.0.1:8080`（需开启 WebSocket `Upgrade` / `Connection` 与 `X-Forwarded-Host` 透传）。
2. 防火墙放行 `UDP 8080`（或宿主机映射的外部 UDP 端口）及 `UDP 49152-49252`。
3. 管理员登录 Web 或桌面端，进入「账号与安全 → 服务端全局配置 → STUN / TURN 内置中继 → 高级配置」，将「对外 STUN / TURN 端口」设为宿主机开放的 UDP 端口（或设置 `XDESK_TURN_PUBLIC_PORT`）即可实时生效。

#### 通过 frp 单 TCP 端口穿透部署（无需映射任何 UDP 端口）

`frpc.toml` 只需映射 1 个 TCP 端口：

```toml
[[proxies]]
name = "xdesk"
type = "tcp"
localIP = "127.0.0.1"
localPort = 8080
remotePort = 8080
```

- **P2P 直连**：自动通过内置公共 STUN 完成打洞，享受 WebRTC UDP 低延迟。
- **P2P 失败兜底**：遇到对称 NAT 或禁 UDP 网络时，自动无缝回退同端口 `/ws/relay` 中转。

#### Linux VPS 宿主机网络模式

如希望容器直接使用宿主机网络，可在 [docker-compose.yml](docker-compose.yml) 中注释 `ports:` 并启用 `network_mode: host`。

</details>

<details>
<summary><b>方式二：单二进制直接部署（无 Docker）与全部环境变量</b></summary>

```bash
cd web && npm ci && npm run build
cd ../server && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o ../bin/xdesk-server-linux-amd64 ./cmd/xdesk-server
XDESK_JWT_SECRET="your-secret" ./xdesk-server-linux-amd64
```

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `XDESK_ADDR` | `:8080` | HTTP / WebSocket 监听地址 |
| `XDESK_DB_PATH` | `./data/xdesk.db` | SQLite 数据库路径 |
| `XDESK_JWT_SECRET` | 自动生成并持久化 | JWT 签名密钥（建议生产环境显式指定） |
| `XDESK_PUBLIC_HOST` | 留空 | 公网域名（含 DDNS）或公网 IPv4，启动时及每 5 分钟自动解析刷新 TURN Relay IP |
| `XDESK_TURN_PORT` | 跟随 `XDESK_ADDR` | 内置 STUN / TURN 容器内监听 UDP 端口 |
| `XDESK_TURN_PUBLIC_PORT` | 留空 | 对外下发的 STUN / TURN 端口覆盖（反代 / 端口映射场景使用） |
| `XDESK_TURN_MIN_PORT` / `MAX_PORT` | `49152` / `49252` | TURN 中继 UDP 转发端口段 |
| `XDESK_TRUSTED_PROXIES` | `loopback` | 允许采信 `X-Forwarded-For/Host` 的反代来源（支持 `loopback` / `private` / `none` / `all` 或逗号分隔 IP/CIDR） |

</details>

---

## 架构概览

```mermaid
flowchart LR
    C["控制端 (macOS / Windows / Linux 原生 Viewer · Web)"]
    S["xdesk-server (信令 · SQLite · 内置 STUN/TURN · /ws/relay)"]
    H["被控端 (xdesk-host 原生采集硬编)"]

    C <-->|"WebSocket 信令 / API"| S
    H <-->|"WebSocket 信令 / 心跳"| S
    C <==>|"1. 局域网 / QUIC 直连 (首选)"| H
    C <==>|"2. WebRTC P2P / TURN 中继"| H
    C <-->|"3. 同端口 /ws/relay 优先级队列中转"| S
    S <-->|"3. 同端口 /ws/relay"| H
```

- **客户端服务端地址配置**：CI 打包时可通过 `server_url` 写入默认地址；运行时随时可在登录页顶部「服务端地址」右侧点击编辑图标修改并保存，无需重新打包。

---

## 本地构建

### macOS 客户端一键构建

```bash
./scripts/build-macos-app.sh
```

脚本会编译前端、原生 `xdesk-host`、`xdesk-viewer` 与 Tauri 应用，并在 `bin/XDesk.app` 生成安装包（检测到本机证书 `"XDesk Local Sign"` 时自动签名）。

### 回归测试

```bash
(cd server && go test -race -timeout=60s ./...)
node --test web/tests/*.mjs
```

### GitHub Actions 自动打包

- **服务端**（[.github/workflows/release-server.yml](.github/workflows/release-server.yml)）：推送 `v*` 标签或手动触发，自动构建多架构 Docker 镜像与 4 平台单二进制。
- **三端桌面客户端**（[.github/workflows/build-client.yml](.github/workflows/build-client.yml)）：自动构建 Windows（`.exe`/`.msi`，内置 `xdesk-host.exe`、`xdesk-viewer.exe` 与 LGPL `ffmpeg.exe`）、macOS（`.dmg`）与 Linux（`.deb`/`.AppImage`，内置 `xdesk-host` 与 `xdesk-viewer`）安装包并附带至 GitHub Release。

---

## 排查指南

<details>
<summary><b>展开查看串流画质、显卡编码、音频、剪贴板与多会话排查细节</b></summary>

- **画质与 ABR**：直连下省流 / 均衡 / 原画目标码率为 `5 / 15 / 35 Mbps`，中继场景自动收敛为 `2.5 / 6 / 12 Mbps`。开启 ABR 后，连续 2 秒出现丢包（`>= 2.5%`）或高延迟（`>= 140ms`）会自动降档，网络恢复稳定后自动回升。主机刷新率会限制最高帧率。
- **实时切换连接模式与常用快捷键**：macOS 原生窗口可点击顶部状态栏或在菜单栏切换（`⌃⌘F` / `⌃⌥F` 全屏、`⌘⇧I` 性能监控）；Windows 原生窗口可在顶部工具栏切换（`F11` / `Ctrl+Alt+F` 全屏、`Ctrl+Shift+I` 性能监控）；Linux 原生窗口支持 `Ctrl+Alt+M` 切连接模式、`Ctrl+Shift+I` 性能监控、`F11` / `Ctrl+Alt+F` 全屏、`Ctrl+Alt+L` 锁定鼠标、`Ctrl+Alt+1/2/3` 切换画质；Web 串流页展开顶部控制栏即可切换（`Ctrl/Cmd+Shift+I` 或 `O` 性能监控）。
- **静态降帧检查**：Windows 和 macOS 原生路径静止时目标约为 `1 FPS`，Windows FFmpeg 硬编路径完全静止时可能为 `0 FPS`；时钟、光标闪烁或移动窗口时会立刻恢复。
- **Windows 显卡编码路径**：在「本机被控设置 → 视频编码偏好」可指定优先 AMD AMF / NVIDIA NVENC / Intel QSV。查看 `%APPDATA%\.xdesk\host.log` 中的 `[capture] active pipeline=` 确认实际路径。运行 `xdesk-gpu-check.exe`（加 `-hevc` 或 `-audio`）可单独压测原生 GPU 编码与 WASAPI 音频采集。
- **剪贴板**：三端被控端均支持文本 + 图片（PNG，上限 4 MiB）同步（macOS `NSPasteboard`、Windows Win32 API、Linux `wl-clipboard` / `xclip`）。纯浏览器通过非 HTTPS 访问时受限于浏览器权限，可按 `Ctrl/Cmd+V` 发送或点击顶部「粘贴远端文本」接收。
- **多会话与日志关联**：使用连接时间与日志中的 `session=` 关联两端记录；单帧编码上限为 `32 MiB`。Windows 原生硬编支持多控制端共享同参数采集编码（可通过 `XDESK_DISABLE_SHARED_GPU=1` 关闭）。

</details>

---

## 开源协议

本项目基于 [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE) 开源。
