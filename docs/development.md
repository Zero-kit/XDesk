# XDesk 本地构建与发布

[English README](../README.md) · [简体中文 README](../README.zh-CN.md) · [使用指南](user-guide.md) · [部署指南](deployment.md) · [工程规范](engineering-standards.md)

本文说明 XDesk 共用配置、多端本地构建、macOS 虚拟手柄发行签名、回归测试以及 GitHub Actions 自动打包流程。

## 本地构建

### 版本和共用设置

| 要调整的内容 | 维护入口 |
| --- | --- |
| 发布版本、Android 构建号、GitHub 更新仓库、桌面及 Android 默认服务地址 | [config/release.json](../config/release.json) |
| 文件传输上限、直连与中继码率（kbps）、本机视频码率上限选项、采集初始码率、桌面主机和虚拟屏默认值 | [config/stream.json](../config/stream.json) |

应用图标以 `client/src-tauri/icons/icon.png` 为源图。换图后安装 Pillow，执行 `bash scripts/sync-icons.sh`，将各端生成的图标与 `config/icons.sha256` 一起提交。日常构建只校验已提交的资源。

调整默认值后，在仓库根目录运行 `python3 scripts/sync-config.py`，将生成的源码、包清单及锁文件一起提交。已保存的用户设置优先。命令行 Host 的授权选项和移动端触控偏好由各端独立管理。

发布新版本时运行 `bash scripts/bump-version.sh 1.2.3`，将示例版本替换为目标版本，也支持 `1.2.3-rc.1`。版本变化时，脚本会同步各端版本、将 Android 构建号加一，并清除上一版本的 `important` 和 `importantReason`。需要提示重要更新时，在升版后设置这两项。重复执行相同版本会保留构建号和更新提示。同版本重新发布 APK 时，可单独提高 `androidVersionCode`。发布标签使用 `v` 前缀，例如 `v1.2.3`。

### 桌面安装包

在 `web` 目录运行 `npm ci` 后，从 `client` 目录运行 `npx @tauri-apps/cli@2 build`。Tauri 调用 [build-desktop.mjs](../scripts/build-desktop.mjs) 构建 Web、Host 和 Viewer。打包前重新创建专用目录 `client/src-tauri/target/xdesk-sidecars`，只收录本次目标平台的组件。Windows 本地打包可设置 `XDESK_BUNDLE_FFMPEG` 指向具有 gfxcapture 的 FFmpeg 可执行文件。CI 会校验 FFmpeg，桌面构建直接复用同一提交的 Web 产物。

### macOS 客户端构建

准备好 Xcode 命令行工具、Go、Node.js、npm、Rust、Cargo 和 Python 3。图标同步脚本需要当前 Python 环境安装 Pillow。首次构建或前端依赖变化后，先安装 Web 依赖。

```bash
(cd web && npm ci)
bash scripts/build-macos-app.sh
```

脚本会校验共享配置，构建内嵌 Web、原生 Host、Viewer 和 Tauri 客户端，生成 `bin/XDesk.app`。可用 `XDESK_SERVER_URL` 指定默认服务器，用 `CODESIGN_IDENTITY` 指定签名身份。脚本会自动查找本地签名证书，找不到时使用临时签名。

**可选的 Mac 虚拟手柄发行构建**

执行 `bin/XDesk.app/Contents/Resources/xdesk-host -gamepad-capability` 可只读查询该进程的授权，输出 `granted` 或 `unavailable`，不会创建手柄。Apple 要求实际创建虚拟 HID 的进程持有 [虚拟 HID 权限](https://developer.apple.com/documentation/bundleresources/entitlements/com.apple.developer.hid.virtual.device)。需为主机辅助程序申请[相应能力](https://developer.apple.com/help/account/capabilities/capability-requests/)，使用包含该权限的 Developer ID 描述文件，按 [Apple 受限权限签名指南](https://developer.apple.com/documentation/xcode/signing-a-daemon-with-a-restricted-entitlement) 独立签名后再签外层应用。

```bash
python3 scripts/package-macos-hid.py \
  --app bin/XDesk.app --profile /path/XDeskHost.provisionprofile \
  --identity 'Developer ID Application: Example (ABCDE12345)' \
  --host-id io.example.xdesk.host --output-dir bin/hid-release
```

将示例替换成获批准的团队签名和辅助程序标识，输出目录须为新目录。授权版的主机位于 `Contents/Helpers/XDeskHost.app/Contents/MacOS/xdesk-host`，正式分发还需完成公证。更新时也需使用带已授权辅助程序的发行包。安装普通版后，虚拟手柄授权不会自动保留。授权只允许创建虚拟设备，[游戏是否识别](https://developer.apple.com/forums/thread/812774)取决于系统和应用。实现遵循 [USB HID Usage Tables](https://www.usb.org/sites/default/files/hut1_5.pdf) 的 Haptics 用法，输出报告依次为强马达触发、强度、弱马达触发、强度。触发值 1 保持，2 停止，3 震动，强度为 0 到 100。默认 2 秒停止，可通过特性报告设置 1 到 10 秒。

Windows / Linux 桌面安装包及 Android APK 的完整依赖与打包步骤可分别参考 [build-client.yml](../.github/workflows/build-client.yml) 和 [build-android.yml](../.github/workflows/build-android.yml)。

### Android 客户端构建

准备 Go 1.26 或更高版本、JDK 17、Android SDK 37.1、NDK 27.2.12479018、Build Tools 36.0.0 和 Gradle 9.5.0。设置 `ANDROID_HOME` 后，在仓库根目录运行以下命令。

```bash
ANDROID_NDK_HOME="$ANDROID_HOME/ndk/27.2.12479018" bash scripts/build-android-aar.sh
(cd mobile/android && gradle :app:testDebugUnitTest :app:lintDebug :app:assembleDebug)
```

脚本在临时目录解析固定版本的移动工具，使用当前 [mobilecore](../server/pkg/mobilecore) 源码生成 `mobile/android/app/libs/xdeskcore.aar`，保留服务端的 Go 模块文件。更新 Go 串流代码或切换分支后重新生成 AAR，以免 Kotlin 调用旧接口。

### 回归测试

在仓库根目录执行。Go 竞态检测需要启用 CGO 和本机编译工具链，Linux 原生 Viewer 还需 SDL2、FFmpeg 开发库和 pkg-config。启用 CGO 编译 Linux 被控端时需要 PipeWire 和 SPA 头文件，在 Ubuntu / Debian 上可安装 `libpipewire-0.3-dev`。各平台依赖可参考 [CI 工作流](../.github/workflows/ci.yml)。

```bash
python3 scripts/sync-config.py --check
bash scripts/sync-icons.sh --check
python3 scripts/test-sync-config.py
python3 scripts/sync-motion.py --check
python3 scripts/check-i18n.py
(cd web && npm ci && npm run typecheck && npm test && npm run build)
(cd server && go vet ./... && go test -race -timeout=90s ./...)
(cd client/src-tauri && cargo test --locked --tests)
```

浏览器回归使用生产构建产物和本地模拟数据。请先在 Web 测试环境中安装 Playwright 和 Chromium。自定义浏览器路径可通过 `CHROMIUM_PATH` 指定。

```bash
(
  cd web || exit 1
  for suite in tests/*-ui.mjs tests/*-layout.mjs; do
    node --experimental-strip-types "$suite" || exit 1
  done
  XDESK_LAYOUT_DARK=1 node --experimental-strip-types tests/i18n-layout.mjs
)
```

### GitHub Actions 自动打包

推送到 `dev` 会运行 GitHub CI 和 Android 签名构建。推送版本标签后，[发布流水线](../.github/workflows/release.yml)构建各端产物和 Docker 镜像。正式版通过 `Verified-From` 关联已验收的预览标签，高风险版本验齐产物后等待审批。Release 公开后才更新对应渠道的 Docker 浮动标签与客户端清单。详细规则见[工程规范与发布契约](engineering-standards.md#4-运维升级与构建产物红线)。

桌面和 Android 均可在账号页的「更新渠道」设置中切换稳定版和预览版。稳定版只跟踪 GitHub 的正式发布，预览版也可接收更新的预发布版本。更新器按版本顺序升级，Android 还会检查已发布的构建号。

「账号 → 关于 XDesk」提供当前版本、项目源码和内置更新记录。正式构建仅展示正式版记录，预览构建同时展示预览版记录。准备新版本时，在 [config/release-history.json](../config/release-history.json) 补上对应的中文更新内容与英文摘要。

- **服务端**（[.github/workflows/release-server.yml](../.github/workflows/release-server.yml)）构建多架构 Docker 镜像，以及 Linux（amd64、arm64）、macOS（arm64）和 Windows（amd64）服务端程序。
- **Android**（[.github/workflows/build-android.yml](../.github/workflows/build-android.yml)）通过 gomobile 生成双架构 `xdeskcore.aar`，再用 Gradle 打包。`dev` 和版本标签需要正式签名，手动构建可在签名密钥缺失时生成调试 APK。需要覆盖安装时请保持签名一致。
- **三端桌面客户端**（[.github/workflows/build-client.yml](../.github/workflows/build-client.yml)）构建 Windows（`.exe`/`.msi`，内置 `xdesk-host.exe`、`xdesk-viewer.exe` 与 LGPL `ffmpeg.exe`）、macOS（`.dmg`）与 Linux（`.deb`/`.AppImage`，内置 `xdesk-host` 与 `xdesk-viewer`）安装包，推送版本标签时上传至 GitHub Release。
