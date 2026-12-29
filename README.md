<div align="center">

<img src="client/src-tauri/icons/128x128.png" width="88" height="88" alt="XDesk" />

# XDesk

**Self-hosted remote desktop and game streaming with a single Go server binary, native clients and a browser controller.**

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

## Why XDesk?

> **Validation status**　144 FPS is a selectable frame rate cap. Hardware decoding, AV1 and experimental HDR10 depend on the host, viewer, drivers and display. This branch has no published two-device results for 1080p144, 4K60 or a two-hour impaired-network run. See [local checks](docs/v0.6.4-acceptance.md) and [measurement procedure](docs/stream-performance.md).

- **Single-Binary Self-Hosting** — Pure Go server embedding the Web UI, SQLite, built-in STUN/TURN, and a single-port WebSocket relay on `:8080`. Works even behind a single forwarded TCP port (e.g. `frp`).
- **Native clients and browser access** — Hardware decoding paths for macOS (VideoToolbox + Cocoa), Windows (Media Foundation + D3D11), and Linux (VA-API/NVDEC + SDL2), alongside a WebCodecs/WebRTC/WebGL2 browser client and Android app.
- **Streaming controls** — Configurable frame rate cap up to 144 FPS, H.264 / H.265 / AV1, adaptive bitrate (ABR), 4:4:4 text clarity mode, experimental HDR10, up to 4 gamepads with rumble, and automatic FPS / desktop smart mouse switching.
- **Smart Multi-Path Transport** — Automatic fallback across LAN / QUIC direct, WebRTC P2P / TURN, and priority-queued single-port WS relay (separating control, audio, and video with stale-frame drop).
- **Built-In Remote Toolkit** — Multi-monitor & wireless virtual displays, dual-pane resumable file manager (up to 512 MiB/file with SHA-256), multi-tab remote terminal, local TCP/UDP port forwarding, app/Steam launcher, privacy mode, and audit logs.

## Quick Start

1. **Start the server with Docker Compose** (from the repo root; or switch `docker-compose.yml` to `image: ghcr.io/zero-kit/xdesk-server:latest`):

   For two devices on the same network, uncomment `XDESK_PUBLIC_HOST` in the Compose file before starting and set it to the Docker host's LAN IP or domain. XDesk includes that address in its generated certificate.

   ```bash
   # Linux first run: ensure ./data is writable by container UID 10001
   [ -d ./data ] || sudo install -d -m 0750 -o 10001 -g 10001 ./data
   docker compose up -d --build
   ```

   Open XDesk at the LAN address (for example, `https://192.168.1.20:8080`) and select **Set up first administrator**. Use the latest one-time token marked `[setup]` in `docker compose logs xdesk-server`. Keep these logs private. You may supply a random `XDESK_SETUP_TOKEN` before startup to keep the token out of logs. New installations disable subsequent registration by default. If you use the generated certificate, compare its SHA-256 fingerprint with `docker compose logs xdesk-server` and [configure trust on each device](docs/deployment.md#同一端口使用-http-和-https). In the setup wizard, copy the LAN address for the other devices.

2. **On the computer you want to control**, install XDesk for Windows, macOS or Linux from the [Download Center](https://zero-kit.github.io/XDesk/#download). Paste the server address, select **Test and save**, sign in and grant the requested system permissions. Fresh installations allow remote desktop connections from devices on the same account by default after sign-in. To turn access on or off, go to **Host settings** → **Sharing and permissions** → **Allow remote control from this account**. In **My devices**, select **Host pairing key** → **Reveal key**.

3. **On the device you will control from**, open the same server address in your browser or enter it in the XDesk client. Sign in with the same account, find the host in **My devices**, and select **Connect**. On each controller’s first connection, use a trusted channel independent of the XDesk server to verify the host’s device ID and transfer the key privately. Enter the key and select [**Save pairing**](docs/user-guide.md#设备配对). Use HTTPS or localhost in a browser.

XDesk keeps your saved settings. If the server has disabled remote control for a device, it stays off. Remote terminal, file management and transfers, port forwarding, startup at system sign-in and automatic virtual displays are separate options, all off by default.

The Linux host syncs up to 128 KiB of clipboard text per copy. For image formats, Windows Viewer text limits, and Linux clipboard prerequisites, see the [user guide](docs/user-guide.md).

For [temporary assistance](docs/user-guide.md#临时远程协助), use separate accounts on the same server. The person at the host must approve each request. Use HTTPS and upgrade the clients and server together.

### Default Ports

| Port | Protocol | Purpose |
| --- | --- | --- |
| `8080` | TCP | Web UI, REST API, WebSocket signaling & single-port relay (`/ws/relay`) |
| `8080` | UDP | Built-in STUN / TURN listener (shares port with HTTP) |
| `49152-49252` | UDP | TURN relay media port range |

Compose now blocks private and CGNAT destinations for the built-in TURN relay by default, including after container recreation. Only if a trusted LAN needs these destinations, set `XDESK_TURN_DENY_PRIVATE=false` in `.env` and run `docker compose up -d`. Standalone binary defaults are unchanged.

For custom ports, reverse proxies (Nginx/Caddy), `frp` single-TCP tunneling, single-binary builds, environment variables, upgrades, and SQLite backups, see the **[Deployment Guide](docs/deployment.md)**.

The container runs as UID 10001. Keep the mounted data directory writable by that user. The bundled server executable is owned by root and has mode `0555`.

Back up your database before upgrading from v0.6.3. On startup, the server upgrades SQLite schema 5 to 6 in a single transaction and keeps existing port-forwarding rules as TCP. See the [upgrade and restore steps](docs/deployment.md#升级与数据备份).

On Windows, the desktop UI starts with your current privileges. Service installation, repair, and removal request administrator approval when needed. Windows host service credentials use machine-bound DPAPI protection. Use **Repair service** to migrate older credentials. See [Windows service credentials, device binding, and logs](docs/user-guide.md#windows-系统服务凭据).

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
