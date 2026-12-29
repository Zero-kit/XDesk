<div align="center">

<img src="client/src-tauri/icons/128x128.png" width="88" height="88" alt="XDesk" />

# XDesk

**开源自建的远程桌面与游戏串流系统，提供 Go 单二进制服务端、原生桌面客户端和浏览器控制端**

[![Latest Release](https://img.shields.io/github/v/release/Zero-kit/XDesk?label=release)](https://github.com/Zero-kit/XDesk/releases)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue.svg)](LICENSE)
[![Docker](https://img.shields.io/badge/docker-ghcr.io%2Fzero--kit%2Fxdesk--server-2496ED?logo=docker&logoColor=white)](https://github.com/Zero-kit/XDesk/pkgs/container/xdesk-server)
![Platforms](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Web%20%7C%20Android-4c1)

[English](README.md) · **简体中文**

[项目官网](https://zero-kit.github.io/XDesk/) · [下载中心](https://zero-kit.github.io/XDesk/#download) · [快速部署](#快速部署) · [为什么选 XDesk](#为什么选-xdesk) · [平台支持](#平台与硬件支持) · [文档导航](#文档导航)

</div>

---

## 界面预览

![XDesk Web 设备墙，显示设备分组、在线状态和连接入口](docs/media/devices-v0.6.1.png)

Web 控制端 v0.6.1 实际运行画面（演示数据）。[观看设备搜索动图](docs/media/device-search-v0.6.1.gif) · 串流内按 `Ctrl/Cmd+Shift+I` 可实时查看传输路径、RTT、码率与帧率，采样口径见[串流性能测试](docs/stream-performance.md)。

WebRTC 媒体时钟、积压恢复和切线期间的输入行为见[串流恢复对照测试](docs/stream-recovery.md)。

## 为什么选 XDesk

> **当前验证范围**　144 FPS 是可配置的帧率上限。硬件编解码、AV1 和实验性 HDR10 取决于主机、查看器、驱动及显示设备。当前分支尚无可发布的 1080p144、4K60 或两小时弱网双机结果。详见[本机验收记录](docs/v0.6.4-acceptance.md)和[实测方法](docs/stream-performance.md)。

- **单二进制轻量化自建** — 纯 Go 服务端内嵌 Web 控制端、SQLite 数据库、内置 STUN/TURN 与单端口 `/ws/relay` 中转（默认 `:8080`）；仅映射 1 个 TCP 端口（如 `frp`）也能开箱使用。
- **原生客户端与网页端** — macOS（VideoToolbox + Cocoa）、Windows（Media Foundation + D3D11）、Linux（VA-API/NVDEC + SDL2）均有原生解码路径，实际使用的解码器以运行记录为准；内置网页端基于 `WebRTC / WebCodecs + Worker + OffscreenCanvas WebGL2` 与 `AudioWorklet`，打开浏览器即可远控。
- **办公与游戏兼顾** — 帧率上限可设为 144 FPS，可选 H.264 / H.265 / AV1、自适应码率（ABR）、4:4:4 文字清晰模式、实验性 HDR10、4 手柄槽位与震动回传、FPS / 桌面智能鼠标自动切换。
- **多路径智能传输** — 在局域网 / QUIC 直连、WebRTC P2P / TURN 与带优先级队列的单端口 WS 中转之间自动回退；控制、音频与视频分开排队，拥堵时丢弃过时视频帧并请求关键帧。
- **内置完整远控工具箱** — 多屏同显与无线副屏、双栏断点续传文件管理（单文件 512 MiB，SHA-256 校验）、多标签远程终端、本地 TCP / UDP 端口转发、应用与 Steam 启动器、隐私模式与审计日志。

## 快速部署

1. **使用 Docker Compose 启动服务端**（仓库根目录；预构建镜像可在 `docker-compose.yml` 中改用 `image: ghcr.io/zero-kit/xdesk-server:latest`）：

   两台设备在同一局域网时，先在 Compose 文件中取消 `XDESK_PUBLIC_HOST` 的注释，填入 **Docker 宿主机的局域网 IP 或域名**。服务端会把这个地址加入自动签发的证书。

   ```bash
   # Linux 首次新建目录时确保容器用户 UID 10001 可写
   [ -d ./data ] || sudo install -d -m 0750 -o 10001 -g 10001 ./data
   docker compose up -d --build
   ```

   用局域网地址打开 XDesk（例如 `https://192.168.1.20:8080`），点击「初始化管理员」。从 `docker compose logs xdesk-server` 中读取最近一次启动时带 `[setup]` 的一次性令牌，请勿公开日志。也可以在启动前私下设置随机的 `XDESK_SETUP_TOKEN`，服务端将不再打印令牌。新安装默认关闭后续注册。如果使用自动证书，先和 `docker compose logs xdesk-server` 中的 SHA-256 指纹核对，再在[每台接入设备上配置信任](docs/deployment.md#同一端口使用-http-和-https)。在初始化向导中复制「其他设备接入地址」。

2. **在要被控的电脑上**，从[下载中心](https://zero-kit.github.io/XDesk/#download)安装 Windows、macOS 或 Linux 桌面端。粘贴服务端地址，点「测试并保存」后登录，按提示授予系统权限。新安装的桌面端登录后默认允许同账号设备连接远程桌面，可在「本机被控 → 共享与权限」中打开或关闭「允许同账号控制本设备」。在「我的设备」点「本机配对密钥」→「显示密钥」。

3. **在用来控制的另一台设备上**，用浏览器打开同一个服务端地址，或在 XDesk 客户端填写该地址。登录同一个账号，在「我的设备」找到被控电脑，点「连接」。每台控制端首次连接时，须通过独立于 XDesk 服务端的可信渠道核对被控电脑的设备 ID 并私下传递密钥。输入密钥并[保存配对](docs/user-guide.md#设备配对)。浏览器请用 HTTPS 或 localhost。

XDesk 沿用已保存的设置，服务端已禁用远程控制的设备保持禁用。远程终端、文件管理与传输、端口转发、系统登录自启和自动虚拟屏默认关闭，可按需分别开启。

需要其他账号帮忙时，可使用[临时远程协助](docs/user-guide.md#临时远程协助)。双方使用同一服务器上的独立账号。请使用 HTTPS，并将客户端和服务端配套升级。

Linux 被控端每次最多同步 128 KiB 的剪贴板文本。图片格式、Windows 查看器的文本上限和 Linux 依赖见[用户手册](docs/user-guide.md)。

### 默认端口

| 端口 | 协议 | 用途 |
| --- | --- | --- |
| `8080` | TCP | Web 控制端、REST API、WebSocket 信令与单端口中转（`/ws/relay`） |
| `8080` | UDP | 内置 STUN / TURN 入口（与 HTTP 共用同端口） |
| `49152-49252` | UDP | TURN 中继媒体转发端口段 |

使用 Compose 新建或重建容器时，内置 TURN 默认禁止向私网及 CGNAT 目标转发。仅当可信局域网确需此类中继时，在 `.env` 设置 `XDESK_TURN_DENY_PRIVATE=false` 并执行 `docker compose up -d`。独立二进制默认值不变。

自定义端口、Nginx/Caddy 反向代理、外部 TLS 证书、`frp` 单 TCP 穿透、单二进制部署、环境变量表以及升级备份步骤，请参阅 **[部署指南](docs/deployment.md)**。

容器以 UID 10001 运行，挂载的数据目录需允许该用户写入。镜像中的服务端可执行文件由 root 拥有，权限为 `0555`。

从 v0.6.3 升级前，请备份数据库。服务端启动时会在一个事务中将 SQLite 结构从版本 5 升到 6，已有端口转发规则保留为 TCP。详见[升级与恢复步骤](docs/deployment.md#升级与数据备份)。

Windows 桌面端以当前用户权限启动。安装、修复或卸载系统服务时按需请求管理员授权。Windows 被控服务通过本机 DPAPI 加密凭据。可用「修复系统服务」迁移旧凭据。详见 [Windows 系统服务凭据、设备绑定与日志](docs/user-guide.md#windows-系统服务凭据)。

## 平台与硬件支持

| 平台 | 控制端（Viewer） | 被控端（Host） | 视频硬编 / 硬解 | 音频 | 剪贴板 |
| --- | --- | --- | --- | --- | --- |
| **macOS** | 原生 Cocoa + VideoToolbox | ScreenCaptureKit + VideoToolbox | H.264 / H.265（支持机型可接收 AV1） | CoreAudio (Opus) | 文本 + 图片 |
| **Windows** | 原生 Win32 + D3D11 + MediaFoundation | DXGI + Hardware MFT / FFmpeg 硬编 | H.264 / H.265 / AV1（硬件支持时） | WASAPI (Opus) | 文本 + 图片 |
| **Linux** | 原生 SDL2 + FFmpeg | X11 + FFmpeg / Wayland + PipeWire | VA-API / NVDEC（自动回退软解） | PulseAudio / SDL2 (Opus) | 文本 + 图片 |
| **Web 浏览器** | WebRTC + WebCodecs（Worker + WebGL2） | — | H.264 / H.265 / AV1（依赖浏览器） | WebRTC / AudioWorklet Opus | 文本 + 图片 |
| **Android** | 触控、外接键鼠、虚拟按键、手柄 | 屏幕共享（仅观看） | MediaCodec（H.264 / H.265 / AV1） | 播放与可选共享音频 | 文本 |

> **支持范围说明**：桌面串流、文件管理与远程终端为主力稳定功能。**HDR10**（仅 Windows 主机与 QUIC/WS 路径）为默认关闭的实验功能；**macOS 虚拟手柄**需申请 Apple 虚拟 HID 受限权限，否则可启用内置键鼠映射回退；**Linux Wayland** 采集与输入依赖 `xdg-desktop-portal` 与 PipeWire。详见[跨端功能矩阵](docs/feature-matrix.md)与[使用指南](docs/user-guide.md)。

## 架构概览

```mermaid
flowchart LR
    C["控制端 (macOS / Windows / Linux 原生 Viewer · Web · Android)"]
    S["xdesk-server (信令 · SQLite · 内置 STUN/TURN · /ws/relay)"]
    H["被控端 (桌面 Host · Android 屏幕共享)"]

    C <-->|"WebSocket 信令 / API"| S
    H <-->|"WebSocket 信令 / 心跳"| S
    C <==>|"1. 局域网 / QUIC 直连（支持时）"| H
    C <==>|"2. WebRTC P2P / TURN 中继"| H
    C <-->|"3. 同端口 /ws/relay 优先级队列中转"| S
    S <-->|"3. 同端口 /ws/relay"| H
```

## 文档导航

| 主题 | 文档 |
| --- | --- |
| 日常操作、原生查看器菜单、虚拟屏、多屏与启动器、手柄震动、快捷键、端口转发与故障排查 | [使用指南](docs/user-guide.md) |
| Docker Compose、升级备份、HTTPS/TLS、反代、`frp`、单二进制与环境变量 | [部署指南](docs/deployment.md) |
| 跨端功能覆盖与验收清单 | [跨端功能矩阵](docs/feature-matrix.md) |
| 本地构建、三平台 CI、Windows 覆盖升级与 macOS 签名 | [本地构建与发布](docs/development.md) |
| 总体架构、协议与仓库结构 | [DESIGN.md](DESIGN.md) |
| 传输选择、采集状态、WebRTC 编码协商与串流恢复 | [P2P 与传输层](docs/p2p-transport-architecture.md) · [串流恢复](docs/stream-recovery.md) |
| 虚拟显示器、混合缩放多屏与本地 TCP / UDP 端口转发 | [虚拟显示器指南](docs/virtual-display.md) · [本地端口转发](docs/port-forward.md) |
| 性能口径、优化计划与工程规范 | [串流性能测试](docs/stream-performance.md) · [串流性能优化计划](docs/stream-optimization-plan.md) · [工程规范](docs/engineering-standards.md) |
| 版本历史、变更记录与下载 | [GitHub Releases](https://github.com/Zero-kit/XDesk/releases) · [下载中心](https://zero-kit.github.io/XDesk/#download) |

## 开源协议

本项目基于 [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE) 开源。
