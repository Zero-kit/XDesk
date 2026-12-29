# XDesk 部署指南

[English README](../README.md) · [简体中文 README](../README.zh-CN.md) · [使用指南](user-guide.md) · [开发与构建](development.md)

本文汇总 XDesk 服务端的 Docker Compose 部署、升级与备份、HTTPS/TLS、反向代理、`frp` 单端口穿透、单二进制构建环境变量以及客户端连接配置。

新注册、用户改密、管理员建号和重置密码均要求至少 15 个 Unicode 码点且 UTF-8 编码不超过 72 字节。中文和组合表情可能先达到字节上限。现有密码仍可登录，建议升级后主动修改较短的密码。

## Docker Compose 部署

在仓库根目录启动服务。默认从源码构建，数据库保存在宿主机的 `./data` 目录。Linux 首次部署前请确保该目录对容器用户 UID 10001 可写。

服务进程以 UID 10001 运行。`/app/xdesk-server` 由 root 拥有，权限为 `0555`。`/app/data` 供运行用户写入数据库和自动签发的 TLS 文件。

如果其他设备从局域网接入，先在 Compose 文件中启用 `XDESK_PUBLIC_HOST`，填实际使用的宿主机局域网 IP 或域名。

```bash
# 仅首次在 Linux 新建目录时执行
[ -d ./data ] || sudo install -d -m 0750 -o 10001 -g 10001 ./data
docker compose up -d --build
```

启动后可直接打开 `https://localhost:8080`。服务端默认离线生成自签名证书，首次连接请对照服务端日志核对 SHA-256 指纹。也可在本机使用 `http://localhost:8080`。在登录页点击「初始化管理员」，输入账号、密码和一次性初始化令牌。其他设备填写可访问的服务器地址。首次启动时，服务端会生成 JWT 签名密钥并保存在 SQLite 中。若使用外部密钥，请通过 `XDESK_JWT_SECRET` 持续传入同一值。

空库启动时，服务端会在本机启动日志中打印一条带 `[setup]` 的随机令牌。使用 Compose 时，可由部署者在受控终端查看 `docker compose logs xdesk-server`。请勿公开或转发启动日志。空库重启会替换自动生成的令牌。如果将日志发送到共享平台，请在启动前通过私密环境变量 `XDESK_SETUP_TOKEN` 提供单行高熵随机值（24–256 字节），这时日志不会输出令牌。初始账号创建成功后令牌即失效，可从运行配置移除。

首个账号创建请求为 `POST /api/auth/register`，在 JSON 中额外提供 `setup_token`。空库不接受无令牌注册。后续注册默认关闭，需要管理员显式开启，已有用户的数据库保留原注册设置。公开的 `/api/health` 不再提供 `initialized`，请更新客户端后接入。登录按来源 IP 每分钟限制 20 次，同时按去除首尾空格并转小写的账号每分钟限制 10 次，注册按来源 IP 每分钟限制 10 次。返回 HTTP 429 后请稍候再试。

桌面端首次检测到默认地址不可达时会展开地址栏，之后也可以从登录页编辑地址。Android 可在登录页编辑地址。输入管理员提供的服务端地址并点击「测试并保存」。省略协议时使用 HTTPS。连接成功后显示响应时间，检测失败时保留当前服务器和地址草稿。Android 访问局域网时可在此授权。

使用预构建镜像时，在 [docker-compose.yml](../docker-compose.yml) 中启用 `image: ghcr.io/zero-kit/xdesk-server:latest` 并移除 `build` 段，执行 `docker compose pull && docker compose up -d`。镜像支持 `linux/amd64` 和 `linux/arm64`。

测试环境可用 `ghcr.io/zero-kit/xdesk-server:dev` 跟踪最新预览版，或使用 `:0.6.2-dev.1` 这样的固定标签部署指定预览版。

---

## 升级与数据备份

信令和媒体封装仅使用当前格式。升级时请一并替换服务端、桌面主控与被控组件、Android 客户端，并刷新已打开的浏览器页面。

升级会保留桌面端已保存的设置，服务端已禁用远程控制的设备保持禁用。桌面主机配置缺字段或包含未知字段时会关闭远控、文件、终端、端口转发和自启，需在客户端重新确认设置。

**升级无人值守设备前请先安排本地恢复手段。** 新版直连和中继都要求[设备配对](user-guide.md#设备配对)，旧版的账号登录和 Host 设备凭据无法代替配对。请在维护窗口内打开被控端桌面客户端，按需修复或同步 Windows 服务，将密钥通过独立可信渠道导入每台控制端。命令行部署需另配 `XDESK_ENDPOINT_KEY`。离开现场前先重启被控端并验证重连。缺少密钥时服务不会退回旧协议。

服务端启动时统一准备 SQLite 数据库。空库会创建所有功能需要的结构，版本 5 的库会在一个事务中升级到版本 6，原有端口转发规则保留为 TCP。服务端在提交前核对当前结构，缺少必需的表、字段、索引或触发器时会打印具体名称并停止启动。失败的迁移会回滚，未识别的结构版本会被拒绝。可用 `sqlite3 -readonly data/xdesk.db 'PRAGMA user_version;'` 查看当前版本。

升级前建议先对 SQLite 数据库做一致性备份（避免直接拷贝运行中的 WAL 文件）：

```bash
sqlite3 data/xdesk.db ".backup data/xdesk.db.bak"
# 或先停止容器再备份整个 ./data 目录：
docker compose stop && cp -a data data.bak && docker compose up -d
```

SQLite 的 `.backup` 不包含自动生成的 TLS 文件。如需保留原有证书身份，请一并安全备份 `data/xdesk.db.tls/`，恢复时保持私钥仅服务端用户可读。

生产环境推荐使用固定版本标签。完成备份后修改镜像标签，再执行 `docker compose pull && docker compose up -d`。若回滚到 v0.6.3，先停服务，再用升级前的备份恢复版本 5 的数据库（用 SQLite 恢复或恢复完整备份目录），然后启动旧服务端并换回配套客户端。

---

## 端口说明

| 端口 | 协议 | 用途 |
| --- | --- | --- |
| `8080` | TCP | Web 控制端、REST API、WebSocket 信令与单端口中转（`/ws/relay`） |
| `8080` | UDP | 内置 STUN / TURN 入口（与 HTTP 共用同端口） |
| `49152-49252` | UDP | TURN 中继媒体转发端口段 |

---

## 自定义端口与 HTTPS / TLS 配置

### 自定义宿主机端口（例如改用 `18080`）

在 [docker-compose.yml](../docker-compose.yml) 的 `environment` 下设置 `XDESK_PUBLIC_HOST` 为公网域名或 IP。使用以下命令将 HTTP 和 STUN/TURN 的宿主机端口同时映射到 `18080`。

```bash
XDESK_PORT=18080 docker compose up -d
```

后续重建容器时继续传入 `XDESK_PORT`，也可将其写入同目录的 `.env` 文件。

### 同一端口使用 HTTP 和 HTTPS

直接运行 `./xdesk-server` 就能在 `XDESK_ADDR` 上使用 HTTP、HTTPS、WS 和 WSS。默认不需要网络、域名或预先配置的证书。设置 `XDESK_HTTPS_ONLY=true` 可关闭明文入口，包括使用自签名证书时。

**自动证书**

- 每个部署独立生成自签名服务器证书和私钥，存储目录为 `XDESK_DB_PATH` 后加 `.tls/`，默认为 `./data/xdesk.db.tls/`，容器内为 `/app/data/xdesk.db.tls/`。可向客户端提供 `cert.pem`，请勿传出 `key.pem`。使用内存数据库时证书仅在进程内有效。
- 证书覆盖 `localhost`、IPv4 和 IPv6 回环地址及明确指定的监听主机。未设置对外地址时，签发时加入本机主机名，监听所有接口时还会包含本机私网 IP。这些名字和地址对连接者可见。容器、端口映射或局域网地址发生变化时，可在启动前设置 `XDESK_PUBLIC_HOST` 为实际访问的域名或 IP。例如 `XDESK_PUBLIC_HOST=192.168.1.20 ./xdesk-server`。指定后不再自动发现主机名和网卡地址。
- 重启复用已有证书。显式配置的地址范围变化或证书有效期剩余 30 天时，用原私钥重新签发一年有效的证书。默认监听所有接口且未指定对外地址时，自动发现的地址保留至续签，以便容器重建后保持指纹稳定。自签名证书需要客户端信任。请通过可信途径核对服务端启动日志中的 SHA-256 指纹，重新签发后也要重新核对。Android 默认使用系统信任库，也可为指定地址固定指纹。
- 局域网 Docker 首次接入时，在 Compose 的 `environment` 中启用 `XDESK_PUBLIC_HOST`，填 Docker 宿主机的局域网 IP 或域名。把已核对指纹的 `cert.pem` 按各设备的系统或浏览器方式导入信任，然后使用同一个 IP 或域名连接。使用已有可信证书的反向代理时，填写代理的实际 HTTPS 地址。
- 服务器本机可运行 `./xdesk-server -healthcheck`，或执行 `curl --cacert ./data/xdesk.db.tls/cert.pem https://localhost:8080/api/health` 检查 HTTPS。

**使用已有证书**

同时指定 PEM 证书链和私钥时优先使用这对文件，不改动自动证书。示例中的证书需覆盖实际访问的域名。

```bash
XDESK_ADDR=:8080 \
XDESK_TLS_CERT=/etc/xdesk/tls/fullchain.pem \
XDESK_TLS_KEY=/etc/xdesk/tls/privkey.pem \
./xdesk-server
```

配置后可用 `https://desk.example.com:8080` 访问，HTTPS 客户端会使用 WSS。双协议模式也接受 `http://desk.example.com:8080`，不会强制跳转。HTTP 会明文传输登录凭据和会话数据，公网建议同时设置 `XDESK_HTTPS_ONLY=true`，关闭明文入口。请在客户端直接填写最终的 HTTPS 地址。

在 Docker Compose 中改用外部证书时，将证书和私钥放在仓库根目录的 `tls/` 下，取消 [docker-compose.yml](../docker-compose.yml) 中两个证书变量和只读挂载的注释，确保容器用户 UID 10001 能读取证书和私钥。无需额外映射 TCP 端口。可通过 `docker compose exec xdesk-server /app/xdesk-server -healthcheck` 在容器内检查 HTTPS。

外部证书须在有效期内，适用于服务器身份验证，且包含访问域名或 IP 对应的主体备用名称（SAN）。证书配置不完整、文件无法读取、证书无效或密钥不匹配时会停止启动。运行中每分钟检查一次，校验成功后新连接使用更新后的证书。替换失败时继续使用上一对并记录错误。健康检查会核对挂载的证书和服务状态，换证尚未加载时可能短暂失败。外部证书的签发和续期由部署方负责。独立的 TURN over TLS 监听器仍需使用另一 TCP 地址或端口。

---

## 反向代理与单端口穿透

### 套用 Nginx / Caddy HTTPS（`443`）反向代理

HTTPS 反向代理负责 Web 和信令连接。内置 STUN/TURN 还需单独开放 UDP 端口。

1. 将域名反代到 `http://127.0.0.1:8080`（需开启 WebSocket `Upgrade` / `Connection` 与 `X-Forwarded-Host` 透传）。
2. 防火墙放行 `UDP 8080`（或宿主机映射的外部 UDP 端口）及 `UDP 49152-49252`。
3. 管理员登录 Web 或桌面端，进入「账号与安全 → 服务端全局配置 → STUN / TURN 内置中继 → 高级配置」，将「对外 STUN / TURN 端口」设为宿主机开放的 UDP 端口。也可在服务启动前设置 `XDESK_TURN_PUBLIC_PORT`。

让每层受信代理向 `X-Forwarded-For` 追加其实际连接对端的地址。XDesk 从右向左跳过已配置的代理地址，用最近的非代理地址做限流和审计。用明确的 IP 或 CIDR 配置多层反代。使用 `all` 时只读取最右地址，入口必须由代理独占。`X-Real-IP` 单独无效。客户端的服务端地址应直接指向最终入口，API 请求会保留原始重定向响应。

### 通过 frp 单 TCP 端口穿透部署（无需映射任何 UDP 端口）

`frpc.toml` 只需映射 1 个 TCP 端口：

```toml
[[proxies]]
name = "xdesk"
type = "tcp"
localIP = "127.0.0.1"
localPort = 8080
remotePort = 8080
```

客户端仅使用服务端下发的 STUN / TURN 地址，默认使用自建服务。没有可用的 ICE 配置时，仍可尝试局域网连接和 WS 中继。仅转发 TCP 时，内置 STUN/TURN 的 UDP 入口无法通过这条隧道访问。直连失败时，客户端可通过同端口的 `/ws/relay` 中转。

### Linux VPS 宿主机网络模式

如希望容器直接使用宿主机网络，可在 [docker-compose.yml](../docker-compose.yml) 中注释整个 `ports` 配置段并启用 `network_mode: host`。

---

## 单二进制部署与环境变量

在目标主机的仓库根目录执行。以下命令适用于 Linux 和 macOS，需安装 Node.js 22 的最新补丁版或更高版本、npm 和 Go 1.26 或更高版本。先构建 Web，再编译服务端，生成的二进制会包含 Web 页面。

```bash
(cd web && npm ci && npm run build)
mkdir -p bin
(cd server && CGO_ENABLED=0 go build -ldflags="-s -w" -o ../bin/xdesk-server ./cmd/xdesk-server)
./bin/xdesk-server
```

使用 Docker Compose 时，将下表中的服务端变量写入服务的 `environment` 段。

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `XDESK_ADDR` | `:8080` | HTTP、HTTPS、WS、WSS 共用的 TCP 监听地址 |
| `XDESK_TLS_CERT` / `XDESK_TLS_KEY` | 留空 | 留空时离线生成自签名证书。两项同时指定时使用外部 PEM 证书链和私钥 |
| `XDESK_HTTPS_ONLY` | `false` | 设为 `true` 时只允许 HTTPS 和 WSS，适用于自动和外部证书 |
| `XDESK_DB_PATH` | `./data/xdesk.db` | SQLite 数据库路径 |
| `XDESK_SETUP_TOKEN` | 空库启动时随机生成 | 首个管理员的一次性初始化令牌，手动提供时不写日志 |
| `XDESK_JWT_SECRET` | 自动生成并持久化 | JWT 签名密钥（建议生产环境显式指定） |
| `XDESK_PUBLIC_HOST` | 留空 | 外部域名（含 DDNS）或 IP，加入自动证书。启动时及每 5 分钟自动解析刷新 TURN Relay IP |
| `XDESK_TURN_PORT` | 跟随 `XDESK_ADDR` | 内置 STUN / TURN 容器内监听 UDP 端口 |
| `XDESK_TURN_PUBLIC_PORT` | 留空 | 对外下发的 STUN / TURN 端口覆盖（反代 / 端口映射场景使用） |
| `XDESK_TURN_MIN_PORT` / `XDESK_TURN_MAX_PORT` | `49152` / `49252` | TURN 中继 UDP 转发端口段 |
| `XDESK_DISABLE_TURN` | `false` | 设为 `true` 可停用内置 STUN/TURN，仅下发显式配置的地址 |
| `XDESK_STUN_URL` / `XDESK_TURN_URL` | 留空 | 自定义 STUN 和 TURN 地址 |
| `XDESK_TURN_TLS_CERT` / `XDESK_TURN_TLS_KEY` | 留空 | 同时设置证书链和私钥文件路径可开启内置 TURN over TLS |
| `XDESK_TURN_TLS_HOST` | 跟随公网主机名 | 证书覆盖且客户端可访问的 TURN TLS 主机名 |
| `XDESK_TURN_TLS_ADDR` | `:443` | 独立 TURN TLS 监听地址。与 HTTPS 使用不同监听地址，或经 TCP 入口按域名分流。Docker 也需映射此 TCP 端口 |
| `XDESK_TURN_USER` / `XDESK_TURN_PASS` | 留空 | 外部 TURN 服务的用户名和密码 |
| `XDESK_TURN_DENY_PRIVATE` | `false` | 独立二进制默认关闭，Compose 重建容器后默认开启。开启时禁止向私网及 CGNAT 目标中继。可信内网有需要时可在 `.env` 中设为 `false`。回环和链路本地地址始终禁用 |
| `XDESK_TRUSTED_PROXIES` | `loopback` | 允许采信 `X-Forwarded-For/Host` 的反代来源（支持 `loopback` / `private` / `none` / `all` 或逗号分隔 IP/CIDR） |

---

## 客户端服务端地址与 TLS 配置

桌面客户端和 Android 的手动构建工作流可通过 `server_url` 设置默认服务地址。本地构建可设置 `XDESK_SERVER_URL`，未指定时读取 `config/release.json` 的 `defaultServerUrl`。默认的 localhost 只适用于同机测试，分发前请替换为设备可访问的服务地址。管理员可在初始化向导确认并复制其他设备的接入地址。桌面端在尚未保存地址且默认回环地址不可用时直接展开地址配置，平时可点击地址旁的铅笔修改。按 `Enter` 测试连接，成功后自动保存。按 `Esc` 取消。浏览器默认连接当前站点。

Android 和桌面客户端都支持公网及局域网 HTTP。填写完整的 `http://` 地址后点击「测试并保存」。Android 仅向已测试并保存的 HTTP 服务地址发送凭据。省略协议时使用 HTTPS。HTTP 会明文传输凭据和会话数据。

### 自签名证书与证书更新

桌面和 Android 默认使用系统证书信任库。部署自签名证书时，可以先通过可信渠道核对服务端启动日志中的 SHA-256 指纹，再配置系统信任。也可以在客户端登录页核对并固定指纹。

- 桌面端输入 HTTPS 地址，点击「测试并保存」。系统不信任证书时，核对显示的指纹，确认与服务器日志一致后再勾选「我已核对指纹，信任此证书」，重新测试并保存。桌面端会在原生对话框中再次显示目标与指纹。已开启远程控制时，切换服务器也需要本机批准。保存后重新载入界面，更新当前连接允许访问的地址。Android 在地址编辑区查看证书、核对指纹并确认信任。
- 指纹是叶证书 DER 内容的 SHA-256。桌面端按主机和端口保存，HTTPS 和 WSS 共用同一条记录。默认端口为 443。同一主机和端口的不同路径共用指纹。旧版「忽略 HTTPS 证书校验」设置不再生效。
- 独立运行的 `xdesk-host` 和 `xdesk-viewer` 可通过 `-server-cert-sha256` 或 `XDESK_SERVER_CERT_SHA256` 指定经核对的 64 位十六进制指纹，不含冒号。旧参数 `-insecure-tls` 已移除。
- 证书换发后，即使沿用原私钥，固定的指纹也会变化。客户端将拒绝连接。先通过独立渠道核实新指纹。桌面端完全退出后，在用户目录下的 `.xdesk/host_config.json`（Windows 为 `%APPDATA%\.xdesk\host_config.json`）的 `server_tls_pins` 中更新对应主机和端口的值，再重启并测试。使用 Windows 服务时，需以管理员身份重新安装该服务使新指纹生效。无人值守部署请在换发前安排本地维护，或使用系统已信任的证书链。


Android 17 及以上访问局域网服务或使用同网段直连时需授予本地网络权限。在登录页或账号页按提示授权。拒绝该权限仍可登录公网服务，局域网连接会受限。

## 双因素认证与升级

本版把 SQLite 结构从 6 升级到 7。升级前按本文备份，回退旧服务端时恢复对应版本的备份。先更新所有登录客户端，再由用户在「会话与安全」管理双因素认证。验证器使用基于时间的 6 位验证码，每 30 秒更新。已使用的时间步不可重复验证，请保持设备时间同步。启用和关闭时会撤销其他登录会话，被控端也可能需要重新登录。

验证器密钥经服务器密钥派生的密钥加密保存。请独立保管服务端密钥和 8 个一次性恢复码。若使用默认配置，签名密钥与密文同在数据库内，应严格限制备份访问。更换 `XDESK_JWT_SECRET` 会使原验证器密钥无法解密，轮换前先关闭双因素认证，轮换后重新绑定。若已更换，可用未使用的恢复码分别登录和关闭认证，再重新设置。命令行 Host 使用密码登录时通过 `XDESK_OTP` 提供当次验证码，无人值守启动应使用[独立设备凭据](user-guide.md#被控端凭据与-windows-系统服务)。

同源 HTTPS 浏览器登录后，服务端以 `Secure`、`HttpOnly`、`SameSite=Strict` Cookie 保存会话凭证。网页只记录会话编号，请求需同时提交匹配的 `X-XDesk-Session`。反向代理应保留原始 Host（包含非标准端口），不要放宽跨域请求头。旧会话请退出并经 HTTPS 重新登录。HTTP 兼容入口、桌面及移动客户端仍使用 Bearer，请在公网部署中启用 HTTPS。

## 被控端本机确认

交互式桌面运行 `xdesk-host -confirm-connections` 或设置 `XDESK_CONFIRM_CONNECTIONS=true`，可要求每次新建桌面、文件或终端连接前在本机确认。默认关闭。20 秒内未批准、已有弹窗、客户端取消或系统无法显示确认窗口时拒绝连接。Linux 需要 Zenity，macOS 使用系统对话框，Windows 需要可交互的 PowerShell 桌面。无人值守服务不应依赖交互弹窗。

开启此模式时停用独立预览、端口转发、远程电源命令和后台直连升级；保留已批准的连接。部分控制端可能在提示到期前已超时。此选项不控制唤醒包或设备更新任务。
