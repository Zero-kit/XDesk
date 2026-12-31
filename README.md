<div align="center">

<img src="client/src-tauri/icons/128x128.png" width="88" height="88" alt="XDesk" />

# XDesk

**One server for all your computers. Sign in from a browser to control the computers you have authorized.**

[![Latest Release](https://img.shields.io/github/v/release/Zero-kit/XDesk?label=release)](https://github.com/Zero-kit/XDesk/releases)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue.svg)](LICENSE)
[![Docker](https://img.shields.io/badge/docker-ghcr.io%2Fzero--kit%2Fxdesk--server-2496ED?logo=docker&logoColor=white)](https://github.com/Zero-kit/XDesk/pkgs/container/xdesk-server)
![Platforms](https://img.shields.io/badge/platforms-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Web%20%7C%20Android-4c1)

**English** · [简体中文](README.zh-CN.md)

[Website](https://zero-kit.github.io/XDesk/) · [Downloads](https://zero-kit.github.io/XDesk/#download) · [Quick Start](#quick-start) · [Why XDesk?](#why-xdesk) · [Platforms](#platform--codec-support) · [Docs](#documentation)

</div>

---

## Preview

![XDesk Web device wall showing device groups, online status, and quick connect actions](docs/media/devices-v0.6.1.png)

Web controller v0.6.1 with demo data. [Watch the device search demo GIF](docs/media/device-search-v0.6.1.gif) · Check RTT, bitrate, and FPS live inside the stream performance overlay (`Ctrl/Cmd+Shift+I`), or see [stream performance methodology](docs/stream-performance.md).

For WebRTC timing, queue recovery, and input behavior during route changes, see [stream recovery](docs/stream-recovery.md).

[Idle server RSS](docs/stream-performance.md#服务端空闲内存) had a median of 10.59 MiB over 60 seconds on an M1 Pro running 0.6.4-dev.3 with an empty database, no users and TURN disabled. In a [Windows-to-Mac test](docs/v0.6.4-acceptance.md#1308-可控真机断链通过), the native Viewer automatically fell back to WebSocket after a controlled QUIC disconnect. It presented a new frame after 1.102 seconds, and Windows received the subsequent click and keypress. Repeated recovery under impaired network conditions, input-to-display latency, and endurance still need verification.

## Quick Start

Already have an installation link? Open it on the computer you want to control. The administrator handles server setup once.

**New installations need one TCP port.** Before updating an existing server, [check affected hosts](docs/deployment.md#升级前检查) and arrange local recovery for unattended computers.

1. **Start the server.** For a source build, run these commands in the repository root. Replace the example LAN address with one reachable from the other computer. For packaged installations, get the server and clients from [the same release](https://github.com/Zero-kit/XDesk/releases).

   ```bash
   # Linux only, when creating the data directory for the first time
   [ -d ./data ] || sudo install -d -m 0750 -o 10001 -g 10001 ./data
   XDESK_PUBLIC_HOST=192.168.1.20 docker compose up -d --build
   ```

   Save `XDESK_PUBLIC_HOST` in your project’s `.env` file to keep the address across container recreations.

2. **Open XDesk** at `https://192.168.1.20:8080`. Run `docker compose logs xdesk-server` locally to verify the self-signed certificate fingerprint. Select **Set up first administrator** and enter the one-time `[setup]` token. Keep the logs private. See [certificate setup](docs/deployment.md#同一端口使用-http-和-https).
3. **Add a computer.** Check the available operating systems and architectures before copying the installation link or scanning the QR code. Administrators can [host matching packages](docs/deployment.md#提供同版桌面安装包). Install the matching desktop client on the host, copy the server address, sign in to the same account and approve local access and OS permissions. Select **Connect** in the browser. For mutual control, choose **Both** on each computer. No manual key entry is required.

### Network modes

| Mode | Use | Published ports |
| --- | --- | --- |
| Minimal (default) | Browser access, with a self-hosted WebSocket relay if direct connections fail | TCP 8080 |
| Standard | [Add built-in STUN/TURN](docs/deployment.md#选择网络模式) for home networks and NAS deployments | Also UDP 8080 and 49152–49252 |
| Advanced | [Custom TLS, reverse proxies, relay and port mappings](docs/deployment.md) | Deployment-specific |

<details>
<summary>Versions, upgrades and local access</summary>

For unpublished builds, administrators must [build the desktop client](docs/development.md#桌面安装包) from the same source tree as the server. The v0.6.3 and v0.6.4-dev.2 hosts cannot sign in to this branch. Prepare matching clients, local recovery and a backup before [upgrading in batches](docs/upgrade-compatibility.md). Older hosts need one local authorization. Devices disabled on the server stay disabled. Retain standard mode if you rely on UDP.

This branch uses SQLite schema 8. Older binaries require their matching pre-upgrade backups. See [upgrade and recovery](docs/deployment.md#升级与数据备份) and [Windows service and host credentials](docs/user-guide.md#被控端凭据与-windows-系统服务).

New desktop installations disable terminal, files, port forwarding, autostart and automatic virtual displays by default. [Temporary assistance](docs/user-guide.md#临时远程协助) between different accounts requires local confirmation.

</details>

## Why XDesk?

> **Validation status**　144 FPS is a selectable frame rate cap. Hardware decoding, AV1 and experimental HDR10 depend on the host, viewer, drivers and display. Two-device results for 1080p144, 4K60 and eight-hour streaming are pending. See the [acceptance record](docs/v0.6.4-acceptance.md) and [measurement procedure](docs/stream-performance.md).

- **Single-Binary Self-Hosting** — Pure Go server embedding the Web UI, SQLite, built-in STUN/TURN, and a single-port WebSocket relay on `:8080`. Works even behind a single forwarded TCP port (e.g. `frp`).
- **Native clients and browser access** — Hardware decoding paths for macOS (VideoToolbox + Cocoa), Windows (Media Foundation + D3D11), and Linux (VA-API/NVDEC + SDL2), alongside a WebCodecs/WebRTC/WebGL2 browser client and Android app.
- **Streaming controls** — Configurable frame rate cap up to 144 FPS, H.264 / H.265 / AV1, adaptive bitrate (ABR), 4:4:4 text clarity mode, experimental HDR10, up to 4 gamepads with rumble, and automatic FPS / desktop smart mouse switching.
- **Smart Multi-Path Transport** — Automatic fallback across LAN / QUIC direct, WebRTC P2P / TURN, and priority-queued single-port WS relay (separating control, audio, and video with stale-frame drop).
- **Built-In Remote Toolkit** — Multi-monitor & wireless virtual displays, dual-pane resumable file manager (up to 512 MiB/file with SHA-256), multi-tab remote terminal, local TCP/UDP port forwarding, app/Steam launcher, privacy mode, and audit logs.

## Platform & Codec Support

| Platform | Viewer (Controller) | Host (Controlled) | Hardware Video Codecs | Audio | Clipboard |
| --- | --- | --- | --- | --- | --- |
| **macOS** | Native Cocoa + VideoToolbox | ScreenCaptureKit + VideoToolbox | H.264 / H.265 (AV1 decode where supported) | CoreAudio (Opus) | Text + Image |
| **Windows** | Native Win32 + D3D11 + MediaFoundation | DXGI + Hardware MFT / FFmpeg | H.264 / H.265 / AV1 (hardware dependent) | WASAPI (Opus) | Text + Image |
| **Linux** | Native SDL2 + FFmpeg | X11 + FFmpeg / Wayland + PipeWire | VA-API / NVDEC (software fallback) | PulseAudio / SDL2 (Opus) | Text + Image |
| **Web Browser** | WebRTC + WebCodecs (Worker + WebGL2) | — | H.264 / H.265 / AV1 (browser dependent) | WebRTC / AudioWorklet Opus | Text + Image |
| **Android** | Touch, keyboard/mouse, virtual keys, gamepad | Screen sharing (view-only) | MediaCodec (H.264 / H.265 / AV1) | Playback + optional share audio | Text |

> **Support Notes:** Core streaming, file transfer, and terminal workflows are actively maintained across all listed platforms. **HDR10** (QUIC/WS only, Windows host) is experimental and off by default. **macOS virtual gamepad** requires Apple's restricted virtual HID entitlement (otherwise use the built-in keyboard/mouse mapping fallback). **Linux Wayland** capture and remote input depend on `xdg-desktop-portal` + PipeWire support. See the [Cross-Platform Feature Matrix](docs/feature-matrix.md) and [User Guide](docs/user-guide.md) for exact requirements.

## Architecture

```mermaid
flowchart LR
    C["Clients (macOS / Windows / Linux Native · Web · Android)"]
    S["xdesk-server (Signaling · SQLite · STUN/TURN · /ws/relay)"]
    H["Host (Desktop Host · Android Screen Share)"]

    C <-->|"WS Signaling / API"| S
    H <-->|"WS Signaling / Heartbeat"| S
    C <==>|"1. LAN / QUIC Direct (when available)"| H
    C <==>|"2. WebRTC P2P / TURN Relay"| H
    C <-->|"3. Single-Port /ws/relay (Priority Queue)"| S
    S <-->|"3. Single-Port /ws/relay"| H
```

## Documentation

| Topic | Guide |
| --- | --- |
| Everyday usage, native viewer menus, virtual displays, multi-monitor, launcher, gamepads, shortcuts, port forwarding and troubleshooting | [User Guide (中文)](docs/user-guide.md) |
| Docker Compose, TLS, Nginx/Caddy, `frp`, single binary, env vars, upgrades & backups | [Deployment Guide (中文)](docs/deployment.md) |
| Cross-platform support matrix & verification checklist | [Feature Matrix](docs/feature-matrix.md) |
| Local builds, three-platform CI, Windows installer upgrades, and macOS signing | [Development Guide (中文)](docs/development.md) |
| System architecture & repository layout | [DESIGN.md](DESIGN.md) |
| Transport selection, capture state, WebRTC codec negotiation & stream recovery | [P2P & Transport](docs/p2p-transport-architecture.md) · [Stream Recovery](docs/stream-recovery.md) |
| Virtual displays, mixed-DPI monitors & local TCP/UDP port forwarding | [Virtual Display](docs/virtual-display.md) · [Port Forward](docs/port-forward.md) |
| Performance methodology, optimization plan & engineering standards | [Stream Performance](docs/stream-performance.md) · [Stream Optimization Plan](docs/stream-optimization-plan.md) · [Engineering Standards](docs/engineering-standards.md) |
| Releases, version history & changelog | [Releases](https://github.com/Zero-kit/XDesk/releases) · [Download Center](https://zero-kit.github.io/XDesk/#download) |

## License

XDesk is open-sourced under the [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE).
