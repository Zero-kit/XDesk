# XDesk 工程规范与发布契约

[总体架构](../DESIGN.md) · [使用与部署](../README.md)

本文用于 PR 审查、发版前复盘与 AI 全量巡检。所有检查项均应给出明确结论，不得以「能跑就行」跳过。

## 1. 用户体验与 shadcn/ui 视觉红线
- **组件与令牌一致性**：
  - Web 端基础交互原语统一使用 `web/src/components/ui.tsx`（基于 Radix Primitives + `cva` + 标准 CSS 语义变量 `--background` / `--foreground` / `--card` / `--muted` / `--border` / `--ring` / `--destructive`）。
  - **禁止**在业务页面直接裸写原生 `<select>`、`<input type="checkbox">` 或绕开语义变量随意堆砌 `zinc-*` / `amber-*` / `red-*` 硬编码色值。
  - **禁止**重复手写分段切换栏（统一复用 `SegmentedControl`）。
- **浮层与主题连贯性（感知不割裂）**：
  - 所有下拉菜单、弹窗、确认框必须使用 Portal 渲染与视口避让定位（如 `useMenuPlacement`），**禁止**在卡片内部使用未避让的 `absolute top-full` 导致底部裁切或遮挡。
  - 菜单项图标与文本对齐风格、图标尺寸（`w-3.5 h-3.5` / `size-3.5`）保持全站一致。
  - 全屏串流 HUD 展开态与折叠态**统一保持深色半透明毛玻璃浮层**（使用 `hud-surface` / `hud-border` / `hud-text` / `hud-muted`），避免浅色模式下在深色远程画面上方出现刺眼实色白条。
  - 工具窗口（如终端顶部标签栏）必须跟随主窗口明暗主题，**禁止**浅色标题栏紧贴硬编码深色标签栏造成上下断层。
- **跨端视觉、语言与快捷键对齐**：
  - Android Compose（`Theme.kt` / `ZincComponents.kt`）与 Windows/macOS 原生查看器对齐同一套 Zinc 色板、单色 Switch（禁绿色选中态）、柔红底红字危险按钮（禁实心大红按钮）与圆角层级。
  - 中英文切换逻辑全端统一（如 macOS 原生端必须匹配 `en*` 前缀而非严格等于 `"en-US"`），严禁出现半中半英混显；状态文案语义必须准确（如连通性检测中显示「检测中」而非「测速」）。
  - 核心快捷键（全屏、性能浮层、仅观看、工具窗口）在各端保持一致并在[跨端功能矩阵](feature-matrix.md)中有据可查。
- **易用性与错误反馈**：
  - **禁止**在重命名、备注、删除、踢出会话、修改服务端设置等用户操作中写空 `catch` 静默吞错；失败必须通过 Toast 或内联状态提示给出可理解的报错。
  - 成功态与失败态颜色严格区分（错误用 `error-text` / `hud-danger` + `role="alert"`，**禁止**把失败文案渲染为绿色）。
  - 列表与表单兼顾加载态、空态、错误态、窄屏/触控热区、双向横竖屏安全区与无权限引导（macOS 录屏/辅助功能、Android 未知来源安装）。

## 2. 开发架构、解耦与轮子复用红线
- **禁止因过度极简依赖而手造脆弱轮子**：
  - 仅在核心业务与低延迟媒体链路按需自研。
  - 对于 **HTTP/TLS/代理探测、加密哈希（SHA-256）、OS CSPRNG 随机数、JSON 序列化、UI 无障碍交互原语（Select / Checkbox / Switch / Dialog）** 等基础设施，**必须**选用成熟轻量的标准库或官方原语（例如 Web 的 Radix Primitives / `clsx` / `cva`，Rust 的 `ureq` / `sha2` / `getrandom`，Android 的 `kotlinx.serialization`）。
  - **严禁**通过调用外部命令行（`curl` / `shasum` / `sha256sum` / `certutil`）、正则/子串抓取 GitHub HTML 页面、手写 HTTP/1.1 报文解析或弱随机回退（时间戳 + PID + `RandomState`）来替代标准库。
- **端点认证与协议变更**
  - 新增直连或中继路径时，先验证端点身份和会话用途再开放业务数据。密钥缺失、错误或协商失败时停止连接。禁止用登录令牌、设备凭据、未认证的信令或明文帧兜底。
  - 端点密钥和完整协助码不得以明文进入服务端。同账号直接连接只允许转交临时公钥和面向该公钥封装的密文，必须同时核对登录会话、设备归属、有效设备凭据和本机授权。密钥、密文和完整协助码均不得进入 URL、日志、崩溃报告或遥测。涉及线格式的改动需覆盖 Go 与 WebCrypto 互通、移动端回环、错误密钥及跨用途拒绝。详见[端点身份认证](p2p-transport-architecture.md#端点身份认证)。
- **模块化与反耦合**：
  - Host 与 Viewer 主包编排会话和平台生命周期，模块通过显式输入与回调交互。子包不得反向依赖主包。移动平台特定代码后，递归执行子包测试，并检查对应的 CGO 构建和测试入口。
  - 避免单文件混杂多职责（如信令路由、预览图缓存、审计生命周期应拆文件分治）；超大组件与高频 Props/参数膨胀（如 HUD 工具栏）应按职责拆分或分组传参。
  - 跨端共用规则（代理 Fake-IP 过滤、协议常量、画质/显示预设、版本号、图标）必须收敛到单一数据源，**禁止**在多个包/平台之间复制粘贴同一套实现。
- **版本、图标与协议统一**：
  - 版本号与图标严格以 `config/release.json`、`client/src-tauri/icons/icon.png` 为单一数据源，通过 `scripts/sync-config.py` 与 `scripts/sync-icons.sh` 同步（包括 `windows.manifest` 等容易遗漏的清单）并由 CI 强校验。
  - 信令与控制消息只保留当前格式。修改线格式时，在同一变更中同步服务端、桌面、Web、Android、测试和文档。升级与回滚均使用同一批次的构建。
  - 客户端只在收到含非空接收方标识的首条文本消息 `ws.ready` 后开始会话。端口转发校验成功标志和错误信息的一致性。能力协商和消息校验独立执行，详见[传输协议](p2p-transport-architecture.md#信令与控制协议)。
- **统一使用当前结构与协议（参见[核心原则与项目目标](../DESIGN.md#1-核心原则与项目目标)）**：
  - 每次评审顺手检查并清理废弃兼容分支与过时的架构文档描述。

## 3. 安全、性能与长连接稳定性红线
- **安全与隐私边界**：
  - 控制端登录会话与被控端设备授权分开校验。每个新增接口默认只向账号开放。设备调用范围、撤销和跨设备隔离需要配套测试。临时协助每次都要由本机确认，不能自动重试或转为无人值守。
  - 打包后的 Tauri 客户端按窗口授予命令权限。调整命令、窗口标签或 CSP 时，运行 `python3 scripts/test-desktop-permissions.py` 和对应工具窗口回归。增加本机被控权限或首次信任证书要保留原生确认。
  - 服务器信任变更由 Rust 创建独立的本机确认窗口，展示从待写入配置中取出的目标和完整指纹。只有本次窗口能提交一次决定，主窗口和工具窗口无此权限。关闭、取消、超时或配置已变更时均不保存。
  - WS 中转必须完成端点密钥确认后才发送应用数据。调度和丢帧只读取外层元数据，禁止静默回退到明文。修改协议时同步运行 Go、WebCrypto 和移动端互通用例。
  - 本地 IPC 必须使用 OS CSPRNG 生成鉴权 Token 并绑定回环地址；本地文件授权严格限定窗口与目录作用域，防止路径穿越与符号链接逃逸。
  - 客户端自更新强制校验下载源为官方 GitHub Release HTTPS 白名单，校验证书、最小体积、非 HTML 文件头、可执行文件魔数、SHA-256 摘要和[内置公钥 Ed25519 签名](update-channel-policy.md#客户端安装包签名)，校验失败必须删除临时文件并终止安装。
  - **严禁**将登录或设备 Token、协助码、代理凭据、终端输入输出、剪贴板正文或用户敏感错误栈写入审计日志或普通日志文件。空库未配置 `XDESK_SETUP_TOKEN` 时才会在受控启动日志显示一次性初始化令牌。集中采集日志的部署应通过私密配置提供令牌。
  - 公网部署场景关注 `XDESK_TURN_DENY_PRIVATE` 防 SSRF 过滤。
- **低延迟与弱网恢复**：
  - 建连关键路径禁止同步阻塞慢接口或串行网络探测：ICE 配置使用长 TTL + 后台异步续期；STUN 探测必须并发执行并共享总超时预算（且确保 `defer` 复位读截止时间）。
  - 全传输路径（QUIC 与所有 Pion/Web 端 WebRTC）必须过滤代理 Fake-IP（`198.18.0.0/15`）并保留 VPN/CGNAT（`100.64.0.0/10`）与 IPv6；WebRTC 显式开启 `max-bundle` 与 `rtcpMuxPolicy: require`。
- **资源释放与有界日志**：
  - 关窗、断线、切屏、取消传输、进入仅观看模式时，必须释放按住的键鼠/手柄状态、定时器、事件监听、Goroutine、文件句柄与过期连接，杜绝泄漏与卡键。
  - 客户端/更新器本地日志必须有体积上限与截断/轮转策略（如用户状态目录下 `update.log` 上限 512 KiB），防止长期运行无限膨胀。

## 4. 运维、升级与构建产物红线
- **容器隔离与洁净构建**：
  - 维护根目录 `.dockerignore`，排除 `.git`、`client/`、`mobile/`、`bin/`、`data/`、`web/node_modules/` 与本地编译二进制，避免 Docker 上下文膨胀至 GB 级。
  - 多阶段 Dockerfile 必须显式拷贝前端源码与配置，**严禁** `COPY web ./web` 让宿主机 `node_modules` 覆盖容器依赖，并启用 BuildKit 缓存挂载。
  - `.gitignore` 完整覆盖全端临时/构建产物；前端构建（`emptyOutDir: true`）不得删除已追踪的 `server/internal/webui/dist/.gitkeep`，确保构建后 `git status` 干净。
  - 定期清理本地过期测试包与临时归档，严禁将二进制、`.db`、`.log`、`.DS_Store`、`.apk` 提交进 Git。
- **CI/CD 效率**：
  - Go / npm / Rust（`Swatinem/rust-cache@v2`）/ Gradle（`org.gradle.caching=true` & `parallel=true`）缓存必须配齐。
  - 共享 Web 前端产物在多平台矩阵中只构建一次并上传复用，避免多 OS 重复安装与编译。
  - Windows 内置 FFmpeg 使用仓库固定的 LGPL 归档和 SHA-256。可选[自托管镜像](development.md)与上游使用同一校验值。下载失败或摘要不符时仅能回退到同一归档的已校验副本，禁止切换到浮动版本、跳过校验或带着缺失的组件继续发布。
- **升级可靠性**：
  - SemVer 版本比较必须正确处理预发布后缀（如 `1.2.3-rc.1 < 1.2.3-rc.2 < 1.2.3`）。
  - Android 更新器必须验证内置公钥 Ed25519 签名并流式校验 APK SHA-256、检查 `canRequestPackageInstalls()` 未知来源权限，并在构建中（`isBuilding`）给出准确提示而非误报「已是最新」。
  - Windows 静默升级与 NSIS 钩子必须按安装目录路径精准结束自身 `ffmpeg.exe`，**严禁**全局 `taskkill /F /IM ffmpeg.exe` 误杀用户其他进程。
  - SQLite 建库、版本迁移和结构校验统一由服务端启动入口执行。新增结构写入 `server/internal/store/schema.sql`，并为仍支持升级的旧版本提供迁移。结构校验通过后，在同一事务中更新 `PRAGMA user_version`。缺失必需结构时列出名称并回滚，业务请求直接使用当前结构。
  - 部署与 Release Notes 文档必须包含完整端口（含 TURN UDP 端口段 `49152-49252`）及 SQLite WAL 安全备份命令。
- **发布流水线契约（与更新器强耦合，改动前必须核对）**：
  - **三分支流转**：常驻分支为 `feature`、`dev` 和 `main`。日常开发在 `feature` 按功能、修复或重构独立提交，配套测试随功能提交。每次推送运行 CI，禁止从该分支发布。
  - **预览归集**：确认工作区干净、`feature` 最新提交 CI 通过且包含最新 `dev`，暂停向 `feature` 写入。切到 `dev` 执行 `git merge --no-ff --no-commit feature`，核对差异、同步版本配置和构建号后提交一笔 `发布 vX.Y.Z-dev.N 预览版`。第一父提交应为原 `dev`，第二父提交应为已验证的 `feature`。用 `git log --first-parent dev` 查看预览历史和正式回合记录。预览 CI 通过后再打标签。
  - **正式归集**：将验收通过的预览标签用 `git merge --squash <预览标签>` 归集到最新 `main`，每个正式版一笔发布提交。发布后将 `main` 正常合并回 `dev`，核对版本配置冲突，保留原标签和附件，修复发新版本。
  - **立即回同步**：每次预览合并提交后及正式版合回 `dev` 后，立即执行 `git switch feature` 和 `git merge --ff-only dev`，核对版本配置和构建号一致再恢复开发。快进要求 `feature` 仍为 `dev` 祖先。若已有新提交导致分叉，停止快进，检查分支差异，在 `feature` 正常合入 `dev`、解决冲突并重新验证，禁止强制重置或覆盖开发历史。
  - **标签触发统一发布**：发预览版时为选定的 `dev` 提交推送与 `config/release.json` 一致的标签，例如 `v0.6.2-dev.1`。正式标签打在压缩发布提交上，例如 `v0.6.2`。`release.yml` 先校验配置并创建唯一 GitHub Release 草稿，再并行构建服务端二进制、桌面安装包、Android 签名 APK 和多架构 Docker 镜像。各端安装包、二进制和校验文件上传到同一草稿。Docker 构建阶段推送固定版本与提交标签。
  - **预览版本推进**：正式版公开后，下一轮预览必须采用更高的 SemVer，例如 `v0.6.2` 之后从 `v0.6.3-dev.1` 起。草稿和历史预览仍可按原标签查阅。
  - **验收基线**：正式提交使用 Git trailer `Verified-From: vX.Y.Z-dev.N` 明确指定同版本、已公开并完成验收的预览标签。流水线对比文件树，允许升级版本号和 Android 构建号、设置重要更新标记和说明、同步由该预览源码生成的版本字段，以及更新 `config/release-history.json`。改了功能、部署配置或构建脚本就重新发预览并验收。没有预览的紧急修复必须显式声明 `Release-Hotfix: true`，并通过人工审批。
  - **预览验收证据**　记录预览标签、提交 SHA、实际测试包摘要、CI 运行链接和验证范围。涉及权限、协议、媒体或升级的改动，列明对应环境、结果、原始记录与待验项。单元测试、交叉编译、虚拟机和物理设备分别标注。缺少版本要求的真机或长稳证据时，保留预览状态。用 `Verified-From` 晋升前确认该预览已通过约定验收，流水线的文件树对比只验证源码一致性。
  - **公开前门禁**：正式提交必须在 `main` 的第一父链上，且同一提交的 CI 已通过。草稿通过分页验齐各平台资产，并核对 GitHub 上的 APK SHA-256、摘要标记和预期 Android 构建号。用本轮镜像摘要在 AMD64 和 ARM64 启动带空数据卷的容器，检查 SQLite 建库及 `/api/health` 版本。与上一公开正式版相比，涉及安装器、签名、更新器、SQLite、协议、设备凭据、证书信任、桌面权限、Windows FFmpeg 固定来源或发布链路的改动必须在 `release-approval` 环境批准后才公开。仓库需要配置 Required Reviewers，缺少审核规则时高风险发布会失败。
  - **自动公开与渠道推进**：全端构建与公开前门禁通过后，普通正式版和预览版自动公开。高风险正式版先用草稿包验证上一正式版到本版的升级，批准后其余步骤自动执行。公开成功后，发布流水线推进 `:dev` 或 `:latest`，并异步触发独立的 Pages 工作流，预览版使用 `dev`，正式版使用 `main`。Docker 推进按渠道串行并校验同渠道已公开版本的 SemVer 顺序。浮动标签与清单部署可独立重试，公网校验结果记在 Pages 工作流。
  - **审批拒绝**：覆盖安装失败时拒绝公开，在原草稿记录失败原因，弃用该版本号并保留标签、镜像和附件供追溯。修复进入 `dev`，用下一版本号重新走预览验收与正式发布。稳定渠道继续提供上一个公开版本。
  - **构建号门禁**：预览、正式及紧急正式版的 Android 构建号都必须高于两条渠道中所有已公开且带有效 APK 摘要标记的构建号。准备阶段先查一次，实际公开前在共用公开队列中重查。正式标签准备阶段要求同一提交有 `main` push CI 运行记录，拒绝已结束但未成功的运行。CI 排队或运行期间可以构建草稿，公开前必须等 CI 成功。
  - **双渠道更新策略（`stable` / `preview`）**：桌面端与 Android 均支持切换稳定版 / 预览版更新渠道。GitHub Pages 同时发布两份更新清单。稳定清单仅含正式版，预览清单包含正式版与预览版，客户端按 SemVer 选取适用版本。部署必须核验两份公网文件。
  - **项目官网**：GitHub Pages 将 `site/index.html`、官网资源和两份更新清单一起部署，保持清单 URL 不变。官网从当次公开清单读取版本、安装包及校验值。纯官网改动可由 Pages 工作流单独发布。若需重跑旧版本的 Pages 部署，从含有当前官网的分支手动触发工作流，以保留首页和资源。
  - 渠道策略、静态更新清单及安装任务的目标设计见[设备更新管理](update-channel-policy.md)，实施状态以该专题为准。
  - **Tag 强一致门禁与 Windows 安装验收**：推送 `v*` 标签由 `release.yml` 统一触发服务端、桌面三端与 Android 工作流，均以 `sync-config.py --check --tag` 校验标签与 `config/release.json` 一致。预览标签位于 `dev` 的第一父提交链。`sync-config.py` 生成 MSI 的三段数字版本 `主版本.次版本.Android 构建号`，使同版本线的预览版与正式版按构建号升级。Windows runner 校验 NSIS `.exe` 与 MSI `.msi` 均成功产出，涉及 Windows 安装或更新的正式版在审批前验证两种安装包的覆盖安装。Windows Installer 比较产品版本时只使用前三段。MSI 使用的 Tauri WiX 模板随固定 CLI 版本维护，并校验成品动作表中停服、旧包移除、文件安装及恢复的顺序。
  - **桌面端先传安装包和签名、后传 `SHA256SUMS-{target}.txt`**：`web/src/lib/desktopBuild.ts` 与 Rust `updater.rs` 依赖校验文件内的 `# XDesk build: <run_id>-<run_attempt>` 及 `updated_at >= 安装包上传时间` 判定同版本重建就绪，上传顺序不可颠倒。
  - **Android 正式发版强制 Release 签名 + 摘要标记**：`v*` 标签缺少 `ANDROID_KEYSTORE_BASE64` 必须直接失败（仅 `workflow_dispatch` 允许回退 Debug 签名）；附带的 `XDesk-android-build-{code}-{sha256}.txt` 同时承担同版本覆盖更新与 SHA-256 兜底校验。
  - **macOS 构建**在 `macos-26-intel` 上检查 x86_64 和 ARM64 两个 Rust 目标，编译双架构音频测试并在 Intel 上运行。发布使用 Apple Silicon 执行机，首次使用 `macos-26`，重试使用 `macos-15`。打包前在 ARM64 上运行同一音频测试。客户端和两个 Go sidecar 共用 Tauri 配置中的最低系统版本（macOS 12.3）。打包后校验应用签名、二进制架构和 Mach-O 最低系统版本。
  - **前端单次构建跨平台复用**。`build-client.yml` 通过 `build-web` 为三个桌面平台提供同一份前端资源。重试平台任务时可以复用此前的前端资源。每个平台原生程序的 `XDESK_UPDATE_BUILD_ID` 必须和本平台的签名、校验清单一致。判断同版本更新时只比较原生构建号，前端编译时间仅用于诊断。

## 5. 提交规范与发布前统一门禁命令
- 提交说明与 Release 内容使用中文（Release 内容参考历史版本），生成的构建目录排除在提交之外。
- 在 `feature` 按功能拆分提交，关联测试与实现一起提交。按 `config/release.json` 中的版本号归集预览，核对该版本的实现、测试、构建配置和文档后统一验收。
- 在 `dev` 使用 `发布 vX.Y.Z-dev.N 预览版` 作为合并提交标题。正文记录用户可见行为、受影响平台、协议与权限变化、数据迁移和验证结果。预览标签指向对应版本的验收提交。
- 正式发布提交的正文按用户可见行为记录变更。涉及升级要求或默认值变化时，写明受影响的平台、版本与操作。相关设计文档随变更同步更新，便于从发布说明追溯实现。
- 涉及多端或核心链路改动后，按以下顺序执行统一门禁校验（所有命令应 0 报错；新增/修改测试不得误删已有断言）：

```bash
# 1. 单一数据源、图标、多端翻译与动效令牌校验
python3 scripts/sync-config.py --check && \
python3 scripts/test-sync-config.py && \
python3 scripts/test-windows-ffmpeg.py && \
python3 scripts/test-release-policy.py && \
bash scripts/sync-icons.sh --check && \
python3 scripts/check-i18n.py && \
python3 scripts/sync-motion.py --check

# 2. Go 服务端 / Agent / Viewer / MobileCore 静态检查、竞态测试与交叉编译
(cd server && go vet ./... && go test -race -timeout=180s ./... && \
  export CGO_ENABLED=0 && \
  GOOS=linux GOARCH=amd64 go build -o /dev/null ./cmd/xdesk-server && \
  GOOS=linux GOARCH=arm64 go build -o /dev/null ./cmd/xdesk-server && \
  GOOS=darwin GOARCH=arm64 go build -o /dev/null ./cmd/xdesk-server && \
  GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/xdesk-server && \
  GOOS=linux GOARCH=amd64 go build -o /dev/null ./cmd/xdesk-host && \
  GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/xdesk-host && \
  GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/xdesk-viewer && \
  GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/xdesk-gpu-check)

# 3. Web 类型、依赖、单测、生产构建和界面回归（首次在 web 目录运行 npx playwright install chromium --only-shell）
(cd web && npm run typecheck && npm run knip && npm test && npm run build && npm run test:ui) && \
git status --short server/internal/webui/dist/.gitkeep

# 4. Tauri Rust 静态检查与单元测试（CI 在 Linux 运行测试，在 Windows 和 macOS 检查编译）
(cd client/src-tauri && cargo check --locked && cargo test --locked --tests)
```
