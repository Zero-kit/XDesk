# 设备更新管理

**状态：已实现账号默认与设备渠道、静态清单、设备回执和安装任务。Windows MSI 提权及覆盖升级待真机验收。**

[总体架构](../DESIGN.md) · [工程规范与发布契约](engineering-standards.md)

## 客户端安装包签名

桌面和 Android 的本地更新与远程安装任务共用 Ed25519 验签。公钥随当前客户端编译，下载源不能更换它。每个安装包必须附带 `.ed25519` 签名。公钥、签名、版本、文件名、构建号或摘要任一校验失败，客户端终止安装。桌面校验清单只用于发现重建。Android 同时检查系统 APK 签名和版本，缓存命中也要验签并重算文件摘要。

### 发布配置

- 在可信环境中独立保管 Ed25519 私钥。将 PKCS#8 DER 的单行标准 Base64 通过受保护的 GitHub Actions Secret `XDESK_UPDATE_SIGNING_KEY` 仅传给标签签名步骤。切勿将私钥提交到仓库、构建参数或制品。限制发布工作流和版本标签的修改权限。
- 在受控环境通过同名环境变量提供私钥，从 `server` 运行 `go run ./cmd/xdesk-sign-update --public-key` 输出 32 字节公钥的标准 Base64。将该值写入 Actions 仓库变量 `XDESK_UPDATE_PUBLIC_KEY`。标签签名时检查公私钥匹配。未配置密钥的本地构建仍可运行，不能自动安装更新。
- Windows、macOS 和 Linux 以原生程序编译时的 `XDESK_UPDATE_BUILD_ID` 为本机构建号。检查同版本更新时，按数值先比较 `run_id`，再比较 `run_attempt`。只有本平台的 `SHA256SUMS` 清单已就绪且构建号更高才提示。任一构建号缺失或无效时跳过同版本提示，仍可检查更高版本。安装前须验签，并用相同规则再次比较签名中的构建号。
- Android 使用 `versionCode`。签名草稿先上传安装包和签名，再上传重建标记。
- 首次切换和密钥轮换时，通过独立可信的分发渠道安装含新公钥的客户端。旧公钥不接受仅由新私钥签署的更新。旧版 macOS 的本机证书和私钥不会被自动修改，管理员可以通过钥匙串访问单独审查旧的 XDesk Local Sign 身份。新版本不创建本地信任根或重签安装包。

签名文件包含构建号、一个 LF 和标准 Base64 签名，无结尾换行。签名输入为以下 UTF-8 文本，最后一行也以 LF 结束。

```text
XDesk-Update-v1
<含 v 前缀的标签>
<完整文件名>
<构建号>
<64 位小写十六进制 SHA-256>
```

## 1. 核心分层：把三件事彻底解耦

整套系统围绕三个独立维度设计，互不混用：
1. **渠道策略（想要跟什么）**：账号默认渠道 + 单设备覆盖/锁定。
2. **设备实际状态（现在是什么）**：设备自行上报的实际渠道、已处理修订号、当前运行版本（Android 含 `versionCode`）。
3. **安装任务（这次更新到哪一步）**：带唯一任务 ID 的持久化状态机，以**设备重启后上报目标版本**作为最终成功依据。

---

## 2. 静态更新清单（GitHub Pages）

- **生成与部署**：由 `.github/workflows/publish-update-manifests.yml` 部署稳定和预览清单。现有 `manifest-{stable,preview}.json` 只列旧命名版本；`manifest-v2-{stable,preview}.json` 同时收录两种命名的版本。两组清单均使用 `schema: 1`。
  - 预览版和正式版公开后，`release.yml` 分别从 `dev` 和 `main` 异步触发清单部署。旧草稿手动公开时仍由 `release: published` 事件触发。可手动重跑 Pages 工作流并填写要确认的已公开标签。
  - Pages 工作流逐字节核验公网清单和官网资源。清单校验失败时记录预期首版本、公网实际首版本和最后一次响应头。校验结果属于 Pages 工作流。
  - 正式版以 `Verified-From` 绑定已验收的预览标签。发布流水线会在公开之前核对 APK 摘要、构建标记与预期构建号，高风险版本须先通过 `release-approval` 审批。详细规则见[发布流水线契约](engineering-standards.md#4-运维升级与构建产物红线)。
  - 全局串行锁 `update-manifests-pages`（`cancel-in-progress: false`），每次全量重生成四份清单，防旧发布覆盖新清单。
- **清单内容（`schema: 1`）**：仅收录已公开且通过全端资产完整性检查的版本。稳定清单仅含正式版，预览清单含正式版与预览版。每条记录包含 `tag_name`、`prerelease`、`published_at`、`html_url`、`android_version_code` 与已上传资产（名称、官方下载 URL、大小、`updated_at`、SHA-256 摘要）。重要更新额外附带 `important: true` 和可选的 `important_reason`，普通更新默认省略这两个字段。
- **客户端读取与缓存**：
  - 桌面原生更新器和 Android 直接读取发布清单。Web 登录后通过同源 `GET /api/releases/{channel}` 读取。服务端只接受 `stable` 和 `preview`，与更新任务共用固定上游和短时缓存。浏览器保持 `connect-src 'self'`，账号会话只发送给本机配置的 XDesk 服务端。
  - 客户端本地缓存最近一次成功读取的清单及时间戳；网络异常时展示「检查失败 + 上次缓存时间」，仍可查看历史版本信息；新建任务和安装前校验都必须使用当次联网取得并通过校验的清单，安装包仍从官方 GitHub Release 下载并走现有校验。

- **附件排序迁移**：新布局给 Windows、macOS、Linux、Android 安装包依次加 `01-`、`02-`、`03-`、`04-`，服务端加 `10-`，校验清单和 Android 构建标记加 `90-`。签名附件用 `91-<安装包完整文件名>.ed25519`，签名仍绑定安装包的真实文件名。旧布局继续使用 `<安装包文件名>.ed25519`。
- **上线顺序**：先用旧命名发布兼容版并部署四份清单。启用新命名前，在各渠道验证旧客户端能先升级到兼容版，并在兼容版上验证新布局的下载、验签和安装。远程任务还须验证被控端已升级到兼容版。保留兼容版的 Release 及附件，让跳过中间版本的客户端仍能通过旧清单升级。

## 3. 两层渠道模型（账号默认 + 单设备覆盖）

### 3.1 数据模型（SQLite 事务迁移）

1. **账号表 `users` 新增**：
   - `update_channel TEXT NOT NULL DEFAULT 'stable'`（仅允许 `stable` / `preview`）
2. **设备表 `devices` 新增**：
   - **目标策略（所有者写）**：
     - `update_channel TEXT NOT NULL DEFAULT ''`：`""`（跟随账号）/ `"stable"` / `"preview"`
     - `update_channel_locked INTEGER NOT NULL DEFAULT 0`（仅 `update_channel != ""` 时允许为 `1`）
     - `update_channel_rev INTEGER NOT NULL DEFAULT 0`（设备级单调递增修订号）
   - **设备回执（仅对应设备写）**：
     - `reported_update_channel TEXT NOT NULL DEFAULT ''`
     - `reported_update_channel_rev INTEGER NULL`（`NULL` 为从未上报，`0` 为已应用初始策略）
     - `reported_build_code INTEGER NOT NULL DEFAULT 0`（Android `versionCode`，桌面为 `0`）

### 3.2 修订号联动规则

- **修改账号默认渠道**（`PATCH /api/account/update-channel`）：仅当默认值实际变化时，在同一事务中更新 `users.update_channel`，同时把该账号下所有 **`update_channel = ''`（跟随账号）的设备**执行 `update_channel_rev = update_channel_rev + 1`，并广播 `device.update_policy`。
- **修改单设备策略**（`PATCH /api/devices/:id/update-channel`）：在同一事务中校验合法性（禁止空渠道与锁定同时生效），更新 `update_channel` 与 `update_channel_locked`，将该设备 `update_channel_rev = update_channel_rev + 1`，并广播 `device.update_policy`（普通重命名/分组/备注修改不递增修订号；显式重新下发相同目标也递增修订号）。
- **有效目标渠道**：`GET /api/account/update-channel` 返回账号默认值、当前会话关联的设备和各设备的 `effective_update_channel`（设备非空取设备值，为空取账号 `users.update_channel`）与 `update_channel_rev`。同一登记标识内，客户端只比较**单个单调递增整数 `update_channel_rev`**。

### 3.3 生效规则与本机体验

- **未登录状态**：使用本机上次记住的渠道（默认 `stable`）。
- **已登录会话层同步**（桌面 `App.tsx` / `AppShell.tsx`，Android `MainActivity.kt` 会话层）：
  - 监听 `device.update_policy`，并在登录、回到前台、WebSocket 重连时主动拉取渠道策略（Android 即使未开启屏幕共享也生效）。
  - 按 `(serverUrl, userId, deviceId)` 持久化本机已处理的 `applied_rev` 与实际渠道。
  - 本机尚未应用任何修订（`applied_rev = null`），或服务端 `update_channel_rev > applied_rev` 时，原子更新本机渠道为 `effective_update_channel`（若锁定则记录锁定态）、写入 `applied_rev = update_channel_rev`、立即上报回执。有效渠道变化时触发一次更新检查。
  - **本机临时覆盖（未锁定）**：手动修改只影响本机实际渠道，立即上报且保留修订号。新修订到达后重新应用有效策略；也可在本机主动恢复当前策略，无需递增服务端修订号。
  - **锁定**：本机渠道控件禁用，并明确标注「由设备策略锁定」。解除锁定或切回「跟随账号」后，按新 `rev` 同步对应有效渠道。
- **切回稳定版不降级**：已安装更高预览版（如 `v0.6.2-dev.2`）时切回稳定版，后续仅在出现更高正式版（如 `v0.6.2`）时提示升级。

---

## 4. 持久化安装任务与离线边界

设备上线时会读取绑定设备的最新任务，在线设备也会响应策略广播。设备更新管理显示任务状态，允许取消待同步、下载和校验中的任务，也允许在 Android 等待系统确认期间选择「结束等待」。桌面按设备报告的安装包类型选择产物。Linux 系统包仍由系统安装器确认，Android 待确认时保留 PackageInstaller 会话，更新结果以目标版本和构建号启动后回报为准。

### 4.1 任务表 `device_update_tasks`

字段：`id`（唯一任务 ID）、`user_id`、`device_id`、`policy_rev`、`channel`、`target_version`、`target_build_code`、`asset_name`、`asset_url`、`asset_sha256`、`status`、`error_message`、`created_at`、`updated_at`、`installing_started_at`。

### 4.2 状态流转（10 态）

`pending`（等待客户端检查更新）→ `downloading`（下载中）→ `verifying`（校验中）→ [`awaiting_confirmation`（仅 Android 等待设备确认）] → `installing`（安装中）→ `succeeded`（成功）

终态 / 异常态：`satisfied`（已满足）、`failed`（失败）、`timed_out`（超时）、`canceled`（已取消）。

### 4.3 关键边界规则

1. **单设备单活跃任务**：创建新任务时在事务中自动将尚未开始的旧 `pending` 任务置为 `canceled`；若旧任务已进入 `downloading / verifying / awaiting_confirmation / installing`，需先结束旧任务。下载和校验阶段支持普通取消，Android 等待系统确认期间可单独结束服务端等待，安装中的任务在终态或超时后释放名额。
2. **先确认策略再安装**：组合操作（「切渠道并安装」）先等设备回执 `reported_update_channel_rev == update_channel_rev` 且 `reported_update_channel == effective_update_channel`，再下发/执行目标版本任务，杜绝旧渠道抢跑。
3. **幂等与防降级**：客户端按 `task.id` 持久化执行进度，断线重连后继续上报不重复拉起安装器。领取任务和启动安装前都重新核对任务绑定的策略修订号、实际渠道及实时清单中的目标产物；任一不匹配则结束旧任务，提示重新确认。同时校验当前版本：桌面按 SemVer，Android 同时比对 SemVer 与 `versionCode`；已达到或超过目标直接回报 `satisfied`，两者方向冲突则终止并报 `failed`。
4. **重启验收与 10 分钟超时**：
   - 客户端拉起安装程序前上报 `installing`，服务端记录 `installing_started_at` 并启动 10 分钟确认窗口；
   - **Android 等待系统安装确认期间不计入安装超时**。客户端在前台或重连时核对目标版本、构建号和已提交的 `PackageInstaller` 会话。已运行目标版本时补报成功。系统报告取消，或经过短暂等待再次确认无活跃会话时，补报取消。系统返回其他失败时按结果记录；
   - 设备所有者可通过「结束等待」把任务置为 `canceled` 并释放服务端名额。设备上已打开的系统确认框仍可安装。设备若事后装上目标版本，实际版本照常上报，匹配目标版本与构建号的迟到成功回执单独记入审计；
   - 设备重启重新上线后，上报 `task_id` 与新运行版本（Android 含 `versionCode`）匹配目标值，服务端才将任务置为 `succeeded`；
   - 超时标为 `timed_out` 并允许发起新任务重试（重试分配新 `task.id` 并先确认旧安装器或安装会话已退出，再刷新设备当前版本）；过期任务收到与目标版本和构建号匹配的迟到成功回执时写入审计，较新任务状态保持由该任务自身的回执更新。

---

### 4.4 Windows 升级后的被控服务

应用内更新和单独运行的 NSIS、MSI 安装包都会检查服务安装路径，并在覆写文件前等待本安装所属的进程退出。只恢复本次升级停掉的服务，原本暂停的服务回到暂停态。MSI 在提交或回滚时依事务记录恢复服务。安装后需要分别确认客户端版本、系统服务状态和被控端在线状态。

远程安装器使用目标系统的证书信任库向服务端领取任务。使用自签名 HTTPS 时，应先核实服务器证书并在目标系统建立信任。安装器连接失败且任务仍在等待领取时，客户端会把连接失败回报到设备更新管理页。

升级前请为无人值守设备安排本地恢复方式。未授权[同账号连接](user-guide.md#同账号连接)的旧主机需要在本机登录后确认一次用途。确认前服务可以运行，但不会启动被控工作进程。服务端已禁用的设备继续保持禁用。

桌面端注册本机后，若本机和服务端均允许被控，客户端会在刚确认用途或设备离线时尝试同步运行中的服务，核对安装路径、配置文件、服务器、账号和 TLS 设置。恢复登录时可为原设备同步新的设备凭据。用户主动重新登录同一账号后，还可更新绑定的设备 ID。自动同步保留已配置的权限，配置一致时保持服务运行。

如果设备持续离线，请先检查网络，确认本机登录的账号和服务器，再打开「本机被控 → 共享与权限 → 修复系统服务」。确认后将使用当前登录和本机设置重新配置服务，现有远程连接会中断。服务启动后，以「被控端在线」为恢复依据。

## 5. UI 入口与状态文案

桌面客户端每小时静默检查所在渠道。窗口回到前台时，距上次检查满一小时会补查。同一时间只发起一次检查；发现新版后通过侧栏提示，用户点击后进入更新弹窗。

发布配置可设置 `important: true` 并填写可选的 `importantReason`。发布脚本从对应标签生成标记，Pages 将其写入该版本的更新清单。桌面客户端仅在主窗口位于前台、没有其他弹窗和远程串流时主动提示重要更新，每个版本只提示一次。选择「稍后再说」后仍可从侧栏打开更新弹窗。未设置标记的版本沿用静默提示。

1. **「账号 → 更新渠道」**（账号默认渠道）：
   - 保留 2 项 `SegmentedControl`（`稳定版 | 预览版`），副标题说明「决定账号下所有设为「跟随账号」的设备默认渠道」。
   - 同时显示「本机当前渠道」，注明单设备覆盖或锁定状态。在未锁定且本机临时修改时显示「本机临时使用预览版」和恢复按钮。对跟随账号的设备，按钮为「恢复跟随账号」；对单设备覆盖为「恢复设备策略」。
   - 「关于 XDesk」移至账号页最底部，折叠项统一使用旋转 `ChevronRight`。
2. **「我的设备 → 卡片 `⋯` → 更新管理」**（打开统一更新管理 `Dialog`）：
   - **顶部状态条**：当前运行版本、本机实际渠道、策略同步状态 4 态徽标：
     - `待同步`（`reported_rev < rev`）
     - `已应用`（`reported_rev == rev` 且渠道一致）
     - `已在本机调整`（`reported_rev == rev` 且未锁定、本机渠道与策略不同）
     - `尚未上报`（缺少首次回执，提示「等待首次同步或先升级客户端」）
   - **渠道策略区**：3 选 1 `SegmentedControl`（`跟随账号 | 稳定版 | 预览版`）；仅选稳定/预览时显示「锁定渠道」开关。
   - **更新执行区**：展示当前渠道可用最新版本，提供「检查更新」「安装目标版本」「取消 / 重试」，实时显示任务进度与明确状态文案。

---

## 6. 权限与审计

- **权限与双写隔离**：沿用设备所有者权限（后续若需管理员跨账号代管，再加显式授权）；策略与任务由所有者接口写入，设备回执以服务端绑定的会话 `device_id` 为准，不接收调用方指定回执目标。受管设备注册时建立设备凭据，后续会话凭该凭据绑定同一设备；已绑定会话不能改绑。设备重新登记时更新登记标识，本机在登记标识变化时重新应用初始修订。设备回执必须匹配当前策略修订号，服务端拒绝过期或超前回执。
- **审计日志**：记录渠道策略变更、账号默认渠道变更、任务创建/取消/重试与最终结果（含操作者、目标设备、旧/新值、目标版本、IP）。
