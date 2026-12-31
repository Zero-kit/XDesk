<div align="center">

<img src="client/src-tauri/icons/128x128.png" width="88" height="88" alt="XDesk" />

# XDesk

**一个服务端，连接自己的所有电脑。用浏览器登录同一账号，就能远程访问已授权的设备。**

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

0.6.4-dev.3 在 M1 Pro 上的[空闲服务进程 RSS 实测](docs/stream-performance.md#服务端空闲内存)中位数为 10.59 MiB。空库、关闭 TURN、无用户，连续采样 60 秒。[Windows 到 Mac 双机测试](docs/v0.6.4-acceptance.md#1308-可控真机断链通过)中，原生 Viewer 在一次可控 QUIC 断链后自动切回 WS，1.102 秒呈现新画面，Windows 确认收到回退后的鼠标点击和按键。自然弱网下的多轮恢复、端到端输入延迟和长稳仍待验收。

## 快速部署

如果已收到安装链接，直接在要控制的电脑上打开，按[安装指引](docs/user-guide.md#安装第一台电脑)操作即可。下列服务端准备工作只需管理员做一次。

**新装只需一个 TCP 端口。** 已经在用旧版本的管理员请先做[升级前检查](docs/deployment.md#升级前检查)，避免无人值守主机失联。

1. **启动服务端**。从同一份源码构建时，在仓库根目录执行下面两行。将示例 IP 换成其他电脑能访问的宿主机地址。使用发布包时，可从[下载中心](https://zero-kit.github.io/XDesk/#download)选择同一版本的服务端与客户端。

   ```bash
   # 仅限 Linux 首次创建数据目录时执行
   [ -d ./data ] || sudo install -d -m 0750 -o 10001 -g 10001 ./data
   XDESK_PUBLIC_HOST=192.168.1.20 docker compose up -d --build
   ```

   要让容器重建后继续使用这个地址，请将 `XDESK_PUBLIC_HOST` 保存到项目的 `.env` 中。

2. **用浏览器打开服务**。访问 `https://192.168.1.20:8080`。在服务器运行 `docker compose logs xdesk-server`，核对自签名证书指纹，点击「初始化管理员」，输入日志中的一次性 `[setup]` 令牌。请勿转发日志。[证书与初始化说明](docs/deployment.md#docker-compose-部署)
3. **添加一台电脑**。点击「在另一台电脑上安装 XDesk」，核对可用系统与架构后复制链接或扫码。缺包时由管理员[托管同版客户端](docs/deployment.md#提供同版桌面安装包)。在被控电脑安装匹配的桌面端，复制接入地址，登录同一账号并允许被控。确认系统权限后，回到浏览器点击「连接」。两台电脑要互控，首次都选「两者都需要」，无需手动传密钥。

[首次使用页面](docs/media/first-device.png) · [分享安装链接](docs/media/first-device-share.png) · [安装和连接帮助](docs/user-guide.md)

### 选择网络模式

| 模式 | 适用情况 | 端口 |
| --- | --- | --- |
| 极简（默认） | 浏览器远控，直连失败时走自建 WebSocket 中继 | TCP 8080 |
| 标准 | NAS 或家庭网络需要内置 STUN/TURN，使用[标准模式配置](docs/deployment.md#选择网络模式) | 另加 UDP 8080 和 49152–49252 |
| 高级 | 自行设置[证书、代理、TURN 和端口](docs/deployment.md#自定义端口与-https--tls-配置) | 按部署选择 |

<details>
<summary>版本配套、升级和授权</summary>

未发布版本由管理员用[同一份源码构建桌面端](docs/development.md#桌面安装包)。旧标签 v0.6.3 和 v0.6.4-dev.2 的 Host 无法接入本分支。先清点主机、准备现场恢复方式、备份数据与配置，再按[兼容范围分批升级](docs/upgrade-compatibility.md)。没有同账号授权的旧设备必须在本机确认。服务端已禁用的设备保持禁用。使用原来的 UDP 配置时请保留标准模式。

本分支使用 SQLite 结构 8。旧版回退必须同时还原升级前的备份。见[升级与恢复步骤](docs/deployment.md#升级与数据备份)。Windows 服务与独立 Host 另见[设备凭据](docs/user-guide.md#被控端凭据与-windows-系统服务)。

新装桌面端默认关闭终端、文件、端口转发、系统登录自启和自动虚拟屏。跨账号使用[临时协助](docs/user-guide.md#临时远程协助)，由被协助者在本机确认。

</details>

## 为什么选 XDesk

> **当前验证范围**　144 FPS 是可配置的帧率上限。硬件编解码、AV1 和实验性 HDR10 取决于主机、查看器、驱动及显示设备。当前分支尚无可发布的 1080p144、4K60 或 8 小时连续串流的双机结果。详见[验收记录](docs/v0.6.4-acceptance.md)和[实测方法](docs/stream-performance.md)。

- **单二进制轻量化自建** — 纯 Go 服务端内嵌 Web 控制端、SQLite 数据库、内置 STUN/TURN 与单端口 `/ws/relay` 中转（默认 `:8080`）；仅映射 1 个 TCP 端口（如 `frp`）也能开箱使用。
- **原生客户端与网页端** — macOS（VideoToolbox + Cocoa）、Windows（Media Foundation + D3D11）、Linux（VA-API/NVDEC + SDL2）均有原生解码路径，实际使用的解码器以运行记录为准；内置网页端基于 `WebRTC / WebCodecs + Worker + OffscreenCanvas WebGL2` 与 `AudioWorklet`，打开浏览器即可远控。
- **办公与游戏兼顾** — 帧率上限可设为 144 FPS，可选 H.264 / H.265 / AV1、自适应码率（ABR）、4:4:4 文字清晰模式、实验性 HDR10、4 手柄槽位与震动回传、FPS / 桌面智能鼠标自动切换。
- **多路径智能传输** — 在局域网 / QUIC 直连、WebRTC P2P / TURN 与带优先级队列的单端口 WS 中转之间自动回退；控制、音频与视频分开排队，拥堵时丢弃过时视频帧并请求关键帧。
- **内置完整远控工具箱** — 多屏同显与无线副屏、双栏断点续传文件管理（单文件 512 MiB，SHA-256 校验）、多标签远程终端、本地 TCP / UDP 端口转发、应用与 Steam 启动器、隐私模式与审计日志。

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
