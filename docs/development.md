# XDesk 本地构建与发布

[English README](../README.md) · [简体中文 README](../README.zh-CN.md) · [使用指南](user-guide.md) · [部署指南](deployment.md) · [工程规范](engineering-standards.md)

本文说明 XDesk 共用配置、多端本地构建、macOS 虚拟手柄发行签名、回归测试以及 GitHub Actions 自动打包流程。

本轮整改范围、回归结果与待测设备见 [v0.6.4 验收记录](v0.6.4-acceptance.md)。

## 本地构建

### 版本和共用设置

运行配置同步、版本更新或发布脚本前，在当前 Python 环境安装 [锁定的发布依赖](../scripts/requirements-release.txt)。CI 统一使用 Python 3.12。

```bash
python3 -m pip install --only-binary=:all: --require-hashes -r scripts/requirements-release.txt
```

| 要调整的内容 | 维护入口 |
| --- | --- |
| 发布版本、Android 构建号、GitHub 更新仓库、桌面及 Android 默认服务地址 | [config/release.json](../config/release.json) |
| 文件传输上限、直连与中继码率（kbps）、本机视频码率上限选项、采集初始码率、桌面主机和虚拟屏默认值 | [config/stream.json](../config/stream.json) |

应用图标以 `client/src-tauri/icons/icon.png` 为源图。换图后安装 `Pillow==12.2.0` 和 `zopfli==0.4.3`。macOS 和 Linux 使用同一套 Pillow LANCZOS 缩图、PNG 滤波和编码步骤。执行 `bash scripts/sync-icons.sh`，将各端生成的图标与 `config/icons.sha256` 一起提交。日常构建只校验已提交的资源。

Windows MSI 的 `ProductVersion` 为 `主版本.次版本.Android 构建号`，预览版和正式版共用递增构建号。应用内仍显示发布 SemVer。Windows 发布构建会读取成品 MSI，核对版本、停服、移除旧包、安装文件以及提交和回滚动作。

调整默认值后，在仓库根目录运行 `python3 scripts/sync-config.py`，将生成的源码、包清单及锁文件一起提交。已保存的用户设置优先。命令行 Host 的授权选项和移动端触控偏好由各端独立管理。

发布新版本时运行 `bash scripts/bump-version.sh 1.2.3`，将示例版本替换为目标版本，也支持 `1.2.3-rc.1`。版本变化时，脚本会同步各端版本、将 Android 构建号加一，并清除上一版本的 `important` 和 `importantReason`。需要提示重要更新时，在升版后设置这两项。重复执行相同版本会保留构建号和更新提示。同版本重新发布 APK 时，可单独提高 `androidVersionCode`。发布标签使用 `v` 前缀，例如 `v1.2.3`。

### 桌面安装包

分别在 `web` 和 `client` 目录运行 `npm ci`，再从 `client` 运行 `npx --no-install tauri build`。Tauri 调用 [build-desktop.mjs](../scripts/build-desktop.mjs) 构建 Web、Host 和 Viewer。打包前重新创建专用目录 `client/src-tauri/target/xdesk-sidecars`，只收录本次目标平台的组件。Windows 本地打包可设置 `XDESK_BUNDLE_FFMPEG` 指向具有 gfxcapture 的 FFmpeg 可执行文件。桌面构建复用同一提交的 Web 产物。

[FFmpeg 上游留存策略](https://github.com/FFmpeg-Builds/FFmpeg-Builds#release-retention-policy)只保留最近 14 个日构建，每个月最后一次构建保留两年。[当前固定版本](https://github.com/FFmpeg-Builds/FFmpeg-Builds/releases/tag/autobuild-2026-11-30-12-45)列出了所需的 Windows x64 LGPL 静态包。需要长期复现旧版本时，提前将原始 ZIP 归档到受控镜像。

Windows CI 在 [config/windows-ffmpeg.json](../config/windows-ffmpeg.json) 固定 LGPL 归档的标签、文件名和 SHA-256。默认从 `https://github.com/FFmpeg-Builds/FFmpeg-Builds/releases/download` 下载。在 GitHub Actions 仓库变量中设置 `XDESK_WINDOWS_FFMPEG_MIRROR` 可优先访问自托管镜像。填写不含凭据、查询或片段的 HTTPS 目录前缀，例如 `https://mirror.example.org/ffmpeg`，按 `<前缀>/<tag>/<asset>` 存放与上游完全相同的 ZIP 文件。发布前可使用相同的环境变量运行 [下载脚本](../scripts/fetch-windows-ffmpeg.py)。

```powershell
$env:XDESK_WINDOWS_FFMPEG_MIRROR = "https://mirror.example.org/ffmpeg"
python scripts/fetch-windows-ffmpeg.py "$env:TEMP\ffmpeg-win64.zip"
```

镜像地址无效、下载失败或摘要不符时，构建会发出警告并回退到上游。每个来源都必须通过仓库固定摘要校验，且重定向仅允许 HTTPS。上游也失败则终止构建。Windows runner 解压前再核对 ZIP 摘要，并在打包前检查 `gfxcapture` 的显示器、光标和帧率选项。更新归档时同步审查标签、文件名和通过可信渠道确认的摘要，镜像本身不提供校验依据。

### macOS 客户端构建

准备好 Xcode 命令行工具、Go、Node.js、npm、Rust、Cargo 和 Python 3。图标同步脚本需要当前 Python 环境安装 Pillow。首次构建或前端依赖变化后，先安装 Web 依赖。

```bash
(cd web && npm ci)
bash scripts/build-macos-app.sh
```

脚本会校验共享配置，构建内嵌 Web、原生 Host、Viewer 和 Tauri 客户端，生成 `bin/XDesk.app`。可用 `XDESK_SERVER_URL` 指定默认服务器，用 `CODESIGN_IDENTITY` 指定签名身份。未指定签名身份时使用临时签名。客户端不会创建或信任本地签名证书。

macOS 构建会在 Cargo 编译前后[核对 Web 构建目录](../scripts/check-desktop-assets.py)，并检查客户端程序是否包含每个资源的路径，包括延迟加载的页面。不要在同一工作树并行启动 Vite 生产构建。若打包因目录变化失败，等待 Web 构建结束后重新运行脚本。旧应用会保留到新应用完成验证。

本地打包会先清理暂存应用的扩展属性，再依次签名 Host、Viewer、客户端主程序和外层应用。重新签名时保留各可执行文件已有的 entitlements，签名验证通过后替换 `bin/XDesk.app`。受限虚拟 HID 权限通过下方专用流程签发。参见 [Apple 签名指南](https://developer.apple.com/documentation/xcode/creating-distribution-signed-code-for-the-mac/)和[扩展属性清理说明](https://developer.apple.com/library/archive/qa/qa1940/_index.html)。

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

在仓库根目录执行。Go 竞态检测需要启用 CGO 和本机编译工具链，Linux 原生 Viewer 还需 SDL2、FFmpeg 开发库和 pkg-config。启用 CGO 编译 Linux 被控端时需要 PipeWire 和 SPA 头文件，在 Ubuntu / Debian 上可安装 `libpipewire-0.3-dev`。各平台依赖可参考 [CI 工作流](../.github/workflows/ci.yml)。Go 交叉编译检查覆盖服务端发布的 Linux amd64、Linux arm64、macOS arm64 和 Windows amd64，也检查现有无 CGO sidecar 和 Windows GPU 诊断工具。Tauri Rust 在 Linux 运行单元测试，在 Windows 和 macOS 执行 `cargo check --locked`。

Linux 下的 Portal 与 GStreamer 控制握手测试使用本地 Unix 套接字，无需真实桌面授权。Windows 服务日志父进程与工作进程使用文件区域锁协调轮转。服务身份匹配和归档逻辑的回归可在非 Windows 环境运行，原生确认框和服务文件共享仍需 Windows 验证。参见 [Microsoft 文件区域锁文档](https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-lockfileex)。

```bash
python3 scripts/sync-config.py --check
bash scripts/sync-icons.sh --check
python3 scripts/test-sync-config.py
python3 scripts/test-windows-ffmpeg.py
python3 scripts/test-release-policy.py
python3 scripts/test-upload-release-assets.py
python3 scripts/sync-motion.py --check
python3 scripts/check-i18n.py
(cd web && npm ci && npm run typecheck && npm test && npm run build)
(cd server && go vet ./... && go test -race -timeout=180s ./...)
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

日常开发在 `feature` 按功能提交并运行 CI。预览验收时，在 `dev` 用 `git merge --no-ff --no-commit feature` 归集已验证的改动，提交后立即在 `feature` 执行 `git merge --ff-only dev`。详见[三分支流转](engineering-standards.md)。推送到 `dev` 会运行 GitHub CI 和 Android 签名构建。推送版本标签后，[发布流水线](../.github/workflows/release.yml)构建各端产物和 Docker 镜像。正式版通过 `Verified-From` 关联已验收的预览标签，高风险版本验齐产物后等待审批。准备正式版时必须查到标签提交在 `main` 上的 CI 运行记录。CI 运行期间可以构建草稿，只有 CI 成功后才能公开。若推送标签时 CI 记录尚未出现，可在记录出现后重跑发布工作流。Release 公开后才更新对应渠道的 Docker 浮动标签与客户端清单。详细规则见[工程规范与发布契约](engineering-standards.md#4-运维升级与构建产物红线)。

准备正式版时，将预览标签、提交 SHA、实际测试包摘要、CI 链接与验收结果放在同一份可追溯记录中。记录变更涉及的平台、版本迁移、硬件与网络环境、复现命令和未通过或尚未执行的项目。将预览验收后补充的证据保存在对应的验收工单或构建产物中，正式晋升期间改动仓库文档也会触发文件树差异检查。若预览之后改了构建脚本、FFmpeg 固定配置或功能实现，重新发布并验收同版本线的下一个预览。

发布资产逐件上传，单件失败后按 5、10、20 秒退避，最多尝试四次。每次上传前再次确认 Release 仍为草稿，避免对公开版本执行覆盖上传。上传重试可用 `python3 scripts/test-upload-release-assets.py` 本地验证。

桌面和 Android 均可在账号页的「更新渠道」设置中切换稳定版和预览版。稳定版只跟踪 GitHub 的正式发布，预览版也可接收更新的预发布版本。更新器按版本顺序升级，Android 还会检查已发布的构建号。

「账号 → 关于 XDesk」提供当前版本、构建标识、项目源码和内置更新记录。更新比较仍使用共享版本和渠道规则。Web 与桌面构建显示源码修订、构建时间和可用的 CI 构建号。Android 展示安装的 APK 的 SHA-256 与构建号。Go 服务端通过 `--version`、启动日志和健康接口提供二进制 SHA-256、源码修订与数据库目标结构。无 Git 元数据时修订为 `unknown`。发布镜像由流水线传入提交号，本地干净检出可运行 `XDESK_REVISION=$(git rev-parse HEAD) docker compose build xdesk-server`。独立构建以实际产物摘要为准。

正式构建仅展示正式版记录，预览构建同时展示预览版记录。准备新版本时，在 [config/release-history.json](../config/release-history.json) 补上对应的中文更新内容与英文摘要。

- **服务端**（[.github/workflows/release-server.yml](../.github/workflows/release-server.yml)）构建多架构 Docker 镜像，以及 Linux（amd64、arm64）、macOS（arm64）和 Windows（amd64）服务端程序。
- **Android**（[.github/workflows/build-android.yml](../.github/workflows/build-android.yml)）通过 gomobile 生成双架构 `xdeskcore.aar`，再用 Gradle 打包。`dev` 和版本标签需要正式签名，手动构建可在签名密钥缺失时生成调试 APK。需要覆盖安装时请保持签名一致。
- **三端桌面客户端**（[.github/workflows/build-client.yml](../.github/workflows/build-client.yml)）构建 Windows（`.exe`/`.msi`，内置 `xdesk-host.exe`、`xdesk-viewer.exe` 与 LGPL `ffmpeg.exe`）、macOS（`.dmg`）与 Linux（`.deb`/`.AppImage`，内置 `xdesk-host` 与 `xdesk-viewer`）安装包，推送版本标签时上传至 GitHub Release。

### 官网、安装包与发布契约

- **静态官网**：通过预生成的稳定版和预览版清单展示下载。清单请求使用可取消的 8 秒超时。文档按纯文本呈现部署片段，复制优先使用浏览器剪贴板接口，接口失败后尝试兼容复制。
- **Windows MSI**：先停止本安装目录关联的服务和进程，再移除旧包并安装文件。停服状态由 Windows Installer 的提交与回滚动作恢复。MSI 按前三段产品版本比较，第三段使用跨预览版与正式版递增的 Android 构建号。
- **CI 与发布门禁**：Go CI 检查全部服务端发布目标、无 CGO sidecar 和 Windows GPU 诊断工具；Tauri Rust CI 覆盖 Linux、Windows 和 macOS。发布校验读取所有资产页，公开更新说明过滤内部发布 trailer。
- **macOS 签名与授权**：本地 macOS 打包分别签名内置程序，最后签外层应用。受限虚拟 HID 权限由独立的授权版打包流程处理。

### 本机 HTTPS 账号回归

在安装 Go、Web 依赖和 Playwright Chromium 后，从 `web` 运行 `npm run build && node tests/https-account.mjs`。脚本在临时目录构建本机服务端，使用独立 SQLite 数据库、回环地址和自签名证书，关闭 TURN。浏览器检查 CSP、音频模块、首次注册、刷新后会话恢复、TOTP 绑定、恢复码登录和停用。升级检查沿用 Go 实际返回的 CSP 和登录会话，测试拦截同源版本请求并返回固定数据。另从 `server` 运行 `go test ./cmd/xdesk-server -run TestBrowserReleaseCatalog` 复验接口鉴权和版本筛选。两项测试均不依赖线上发布清单。测试退出后清理临时服务与数据。

## 安装包下载复测

安装 Go、Web 依赖和 Playwright Chromium 后，从仓库根目录运行下列命令。请替换示例文件路径，保留与本次版本对应的原文件名。先完成桌面端打包，再运行测试。

```bash
cd web
npm run build
XDESK_TEST_DMG=/path/to/XDesk_0.6.4-dev.3_aarch64.dmg node tests/https-installers.mjs
```

[脚本](../web/tests/https-installers.mjs)把文件复制到临时目录，创建对应版本的 SHA-256 清单并构建本机 HTTPS 服务。先从管理员窗口检查分享入口，再用独立的未登录窗口下载，核对文件名和摘要。移除临时副本后核对页面和旧链接。原始文件不变。未设置 `XDESK_TEST_DMG` 时使用测试字节，适用于 CI。两种方式均不运行安装程序。正式放行前另需在目标系统验证签名、安装、启动、授权和重启恢复。
