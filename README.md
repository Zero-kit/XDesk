# XDesk

开源、自建、低延迟的轻量级远程桌面与游戏串流系统：

- **服务端（`xdesk-server`）**：Go 单二进制，内置 React Web 控制端、纯 Go SQLite 存储（`./data/xdesk.db`）以及与 HTTP 共用同端口的内置 STUN/TURN 中继（`TCP+UDP :8080`）。
- **桌面端（`XDesk`）**：Tauri v2 统一客户端，内嵌零外部依赖的原生被控服务 `xdesk-host`（macOS ScreenCaptureKit + VideoToolbox + AudioToolbox + CGVirtualDisplay；Windows DXGI + Media Foundation MFT + SendInput）。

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
- `XDESK_PUBLIC_IP`：手动指定 TURN 静态公网 IP（多网卡/特殊 NAT 兜底）

---

## 3. 桌面客户端构建

### macOS 本地构建与安装

```bash
./scripts/build-macos-app.sh
```

脚本会编译前端、原生 `xdesk-host` 与 Tauri 应用，并在 `bin/XDesk.app` 生成可执行安装包（检测到本机证书 `"XDesk Local Dev"` 时自动签名）。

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
