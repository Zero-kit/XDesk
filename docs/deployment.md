# XDesk 部署指南

[English README](../README.md) · [简体中文 README](../README.zh-CN.md) · [使用指南](user-guide.md) · [开发与构建](development.md)

本文汇总 XDesk 服务端的 Docker Compose 部署、升级与备份、HTTPS/TLS、反向代理、`frp` 单端口穿透、单二进制构建环境变量以及客户端连接配置。

新注册、用户改密、管理员建号和重置密码均要求至少 15 个 Unicode 码点且 UTF-8 编码不超过 72 字节。中文和组合表情可能先达到字节上限。现有密码仍可登录，建议升级后主动修改较短的密码。

## Docker Compose 部署

**先备齐同一版本的服务端和客户端。** 公开版本可在[同一条发布记录](https://github.com/Zero-kit/XDesk/releases)核对安装包，镜像标签使用相应版本号（去掉开头的 `v`）。开发构建如未发布，请由管理员从同一工作树[构建桌面端](development.md#桌面安装包)，按下方步骤[在本服务提供安装包](#提供同版桌面安装包)。当前源码不接受 v0.6.3 或 v0.6.4-dev.2 标签的 Host。旧主机会收到 HTTP 426，需更换配套客户端并完成本机授权。

在仓库根目录启动服务。默认从源码构建，数据库保存在宿主机的 `./data` 目录。Linux 首次部署前请确保该目录对容器用户 UID 10001 可写。

服务进程以 UID 10001 运行。`/app/xdesk-server` 由 root 拥有，权限为 `0555`。`/app/data` 供运行用户写入数据库和自动签发的 TLS 文件。

如果其他设备从局域网接入，在项目的 `.env` 中设置 `XDESK_PUBLIC_HOST=192.168.1.20`，示例地址换成实际的宿主机 IP 或域名。只需保留一行，重建容器时仍需使用相同配置。

```bash
# 仅首次在 Linux 新建目录时执行
[ -d ./data ] || sudo install -d -m 0750 -o 10001 -g 10001 ./data
docker compose up -d --build
```

启动后可直接打开 `https://localhost:8080`。服务端默认离线生成自签名证书，首次连接请对照服务端日志核对 SHA-256 指纹。也可在本机使用 `http://localhost:8080`。在登录页点击「初始化管理员」，输入账号、密码和一次性初始化令牌。其他设备填写可访问的服务器地址。首次启动时，服务端会生成 JWT 签名密钥并保存在 SQLite 中。若使用外部密钥，请通过 `XDESK_JWT_SECRET` 持续传入同一值。

空库启动时，服务端会在本机启动日志中打印一条带 `[setup]` 的随机令牌。使用 Compose 时，可由部署者在受控终端查看 `docker compose logs xdesk-server`。请勿公开或转发启动日志。空库重启会替换自动生成的令牌。如果将日志发送到共享平台，请在启动前通过私密环境变量 `XDESK_SETUP_TOKEN` 提供单行高熵随机值（24–256 字节），这时日志不会输出令牌。初始账号创建成功后令牌即失效，可从运行配置移除。

首个账号创建请求为 `POST /api/auth/register`，在 JSON 中额外提供 `setup_token`。空库不接受无令牌注册。后续注册默认关闭，需要管理员显式开启，已有用户的数据库保留原注册设置。公开的 `/api/health` 不再提供 `initialized`，请更新客户端后接入。登录按来源 IP 每分钟限制 20 次，同时按去除首尾空格并转小写的账号每分钟限制 10 次，注册按来源 IP 每分钟限制 10 次。返回 HTTP 429 后请稍候再试。

桌面端首次检测到默认地址不可达时会展开地址栏，之后也可以从登录页编辑地址。Android 可在登录页编辑地址。输入管理员提供的服务端地址并点击「测试并保存」。省略协议时使用 HTTPS。连接成功后显示响应时间，检测失败时保留当前服务器和地址草稿。Android 访问局域网时可在此授权。

使用预构建镜像时，在 [docker-compose.yml](../docker-compose.yml) 中启用 `image: ghcr.io/zero-kit/xdesk-server:VERSION`，将 `VERSION` 替换为实际客户端版本号（去掉开头的 `v`），移除 `build` 段，执行 `docker compose pull xdesk-server && docker compose up -d --no-build xdesk-server`。镜像支持 `linux/amd64` 和 `linux/arm64`。

测试环境可用 `ghcr.io/zero-kit/xdesk-server:dev` 跟踪最新预览版，或使用 `:0.6.2-dev.1` 这样的固定标签部署指定预览版。

---

## 提供同版桌面安装包

安装引导有两种来源。分享前先检查，接收方打开 `https://服务器地址/#install` 时再次检查。界面会列出可下载的系统和可识别的架构。请确认包含目标电脑的平台，尤其要区分 Apple Silicon 和 Intel。当前没有文件、版本不一致或检查失败时，分享页不会提供二维码和复制按钮。

- **官方发行版**。不设置 `XDESK_INSTALLERS_DIR` 时，只在用户打开安装引导后查询本服务对应渠道的官方清单。必须是同一版本、上传完成、摘要和文件大小有效的桌面包。服务端以 HEAD 检查官方地址及文件大小，结果缓存 30 秒。接收方浏览器仍需能访问 GitHub 下载地址。服务器能访问不代表另一台电脑也能访问。
- **管理员托管**。设置目录后只使用本地安装包。适合私有网络或未发布版本。无需给普通用户提供编译工具。没有匹配文件时不会改用其他版本或连接外部清单。

### 使用本机构建或可信发行包

1. 只使用来源和版本已核对的文件。将对应版本的安装包及校验清单放在专用目录下。目录名为版本号，去掉开头的 v。文件名以 `XDesk_版本号_` 开头，保留架构名及原后缀。支持 `-setup.exe`、`.msi`、`.dmg`、`.AppImage`、`.deb`、`.rpm`。RPM 也接受 `XDesk-版本号-数字发行号.架构.rpm`。官方清单和本地目录使用同一套版本检查。不得重命名其他版本来充当匹配包。
2. 优先使用经核对的 `SHA256SUMS-windows.txt`、`SHA256SUMS-macos.txt` 或 `SHA256SUMS-linux.txt`。自己构建的包可在构建机上生成 `SHA256SUMS`，每行用两个空格分隔 SHA-256 与文件名。下面以本轮 Apple Silicon 测试包为例，在**仅含该文件的临时目录**执行。交付目录如果已附清单，只需核对，无需重新生成。

```bash
shasum -a 256 XDesk_0.6.4-dev.3_aarch64.dmg > SHA256SUMS
shasum -a 256 -c SHA256SUMS
```

3. 仓库 Compose 部署将上述文件放到宿主机 `./data/installers/0.6.4-dev.3/`，让容器用户 UID 10001 有读取权限。在同一项目的 `.env` 中单独一行写入 `XDESK_INSTALLERS_DIR=/app/data/installers`。新安装按所选模式启动。已安装的服务需保留现有镜像和叠加配置，加入环境变量后重建容器。独立程序将环境变量指向本机的 `installers` 绝对目录，然后重启服务。
4. 服务启动时按清单逐项核对 SHA-256。查看日志 `[installers]` 行确认可用数量，或在浏览器中打开 `/api/installers` 查看版本、来源、文件名、字节数和摘要。使用目标电脑打开安装页并核对实际下载。文件增删或替换后需重启以重新载入清单。删除或替换的原文件不再由旧清单提供。

**公开范围**　列出的安装包及其元数据可被任何能访问该服务的人匿名下载。不要放私密文件或把此目录作为用户上传目录。请将发布目录设为仅管理员可写，服务只需读权限。摘要用来核对内容，发布者身份仍需通过受信渠道和平台签名核实。本入口只用于首次安装，自动更新继续使用原有的签名校验。

## 选择网络模式

| 模式 | 适用场景 | 行为 |
| --- | --- | --- |
| 极简（仓库默认） | 只能访问一个 TCP 端口 | 保留局域网直连和 WebSocket 中继，关闭容器内置 TURN。默认 TCP 8080，无需发布 UDP。 |
| 标准 | 家庭网络或 NAS，需要自动选路和 UDP 中继 | 叠加 `docker-compose.standard.yml`，开启内置 STUN/TURN。默认再映射 UDP 8080、49152–49252。首次从可访问的非回环地址创建管理员时，服务可根据入口记录主机地址。 |
| 高级 | 自定义 TURN、TLS 或反向代理 | 根据实际网络在前两种配置上调整。详见下方[端口说明](#端口说明)和[反向代理](#反向代理与单端口穿透)。 |

新装选择标准模式时，在准备好数据目录后执行以下命令。

```bash
docker compose -f docker-compose.yml -f docker-compose.standard.yml up -d --build
```

客户端可自动选择路径。禁止 UDP 的网络仍可使用 TCP 中继。标准模式的 TURN 默认禁止向私网和 CGNAT 中继。容器的设置不改变独立二进制默认值。原来依赖内置 TURN 的部署切勿直接用新的极简配置替换旧文件，请保留原文件或一起加载标准模式。手工固定端口、外部 TURN 或 TLS 时需复核相应的配置和证书。

## 升级与数据备份

信令和媒体封装仅使用当前格式。升级时请一并替换服务端、桌面主控与被控组件、Android 客户端，并刷新已打开的浏览器页面。

服务器拒绝未声明同账号访问能力的旧主机上线。升级后，已设为「仅控制其他电脑」的设备继续关闭被控。已为当前服务器和账号确认用途的桌面主机沿用该选择。服务端已禁用远程控制的设备保持禁用。桌面主机配置缺少必填字段或包含未知字段时会关闭远控、文件、终端、端口转发和自启，需在客户端重新确认设置。

**升级无人值守设备前请先安排本地恢复手段。** 未授权[同账号连接](user-guide.md#同账号连接)的旧主机在本机重新确认用途前保持离线。请在维护窗口内登录桌面端并按提示授权，核对 Windows 服务同步状态。独立命令行 Host 需要在启动参数中显式添加 `--account-access`，详见[凭据与命令行部署](user-guide.md#被控端凭据与-windows-系统服务)。离开现场前先重启被控端并验证重连。

### 升级前检查

先查看[版本范围、分批清单与兼容周期](upgrade-compatibility.md)。本版迁移评估从 v0.6.4-dev.3 到预定的 v0.6.4，未发布版本不可据此上线。首批一台，随后按账号每批最多三台。每批需在实际重启后验证操作，再复核授权和版本。分批针对桌面客户端，单实例服务端仍需安排维护窗口。

**还在远程出差，且没有第二条恢复路径时，先保持原服务运行。** 旧客户端无法自动获得新版本要求的本机授权。先为每台机下载配套客户端，确认有人能到场或已有其他可靠访问路径，再安排维护窗口。旧服务端不具备新接口时，新客户端可能需要等服务端升级后才能完成最终授权。

1. 已具备预检界面的管理员可在「账号与安全 → 服务端配置 → 服务端升级」检查稳定版，或单独点击「检查所有账号的被控设备」。此操作不变更设备权限。报告按主机列出所属账号、名称、ID、系统、版本和风险。已关闭被控的设备单独计数。
2. 没有预检界面的旧服务端可使用**目标版本的程序**在原服务仍运行时执行下方检查。建议先用 SQLite 在线备份生成独立快照。此命令支持结构 5–8，不启动新服务、不迁移数据库。不要把旧程序直接指向新版数据库。

```bash
umask 077
review=$(mktemp -d)
sqlite3 data/xdesk.db ".backup '$review/snapshot.db'"
./xdesk-server --check-upgrade "$review/snapshot.db"
```

返回码 0 表示没有需现场复核的主机，2 表示存在风险或待确认项，1 表示检查本身失败。快照包含账号数据，请妥善保管并在复核后移除。报告和快照都不应公开。命令行只读取数据库，无法判断主机是否仍在线。

| 状态 | 维护前的动作 |
| --- | --- |
| `legacy` | 记录版本早于 v0.6.4-dev.3。v0.6.3 和 v0.6.4-dev.2 标签的旧 Host 将被拒绝。准备配套客户端和本机授权。 |
| `unknown_version` | 缺少可判定的版本。核对实际客户端构建和授权。 |
| `approval_required` | 没有可用的设备授权。需要本机登录并允许被控。 |
| `offline` 或 `unverified` | 设备离线或只能看到快照。确认开机、服务自启、系统权限和本机授权，再实测重连。 |
| `outside_window` | 目标不在检查程序的声明范围，或客户端版本高于目标。使用目标发行版复核，暂停当前升级。 |
| `account_access_seen` | 当前在线连接已使用独立设备凭据和同账号接入协议。仍需核对目标版本的其他变更，现场确认重启后能否连接。 |

现有检查只覆盖同账号授权迁移，不能预判今后发行版可能新增的协议要求。版本未知或缺少实时证据的设备都不会自动通过。版本信息来自最近一次上报，正式切换前应再次核对。

### 核对构建和结构

本分支的新构建执行 `./xdesk-server --version`，容器内执行 `docker compose exec xdesk-server /app/xdesk-server --version`。命令只读程序文件，不打开数据库。核对运行实例可看启动日志的构建行或 `GET /api/health` 的 `version`、`revision`、`build_sha256` 和 `schema_version`。后者为启动成功时的目标结构。旧构建缺字段时请记录二进制 SHA-256 或容器镜像摘要。请勿转发带初始化令牌的完整日志。

当前分支目标为 **SQLite 结构 8**。可用 `sqlite3 -readonly data/xdesk.db 'PRAGMA user_version;'` 检查磁盘上的结构。当前开发版本已递进为 `0.6.4-dev.3`。先前工作区曾显示与预览标签相同的版本号，排障时仍需一起记录构建摘要、修订号和数据库结构。

| 升级前 | 本次启动执行的迁移 |
| --- | --- |
| v0.6.3，结构 5 | 5 → 6，为原有转发规则补 TCP 协议并更新相关账号同步修订号，继续以下两步 |
| v0.6.4-dev.2 标签，结构 6 | 6 → 7，新增双因素认证表，继续下一步 |
| 结构 7 | 7 → 8，新增独立设备授权表和禁用远控时撤销授权的触发器 |
| 空库或结构 8 | 空库直接创建结构 8，已有结构 8 校验后打开 |

迁移和结构校验在同一事务中执行。缺少表、列、必要索引或触发器会回滚。服务端拒绝未知版本和无版本的非空库。旧程序拒绝结构 8 是预期保护，禁止手改 `user_version`。

### 备份、升级与恢复

以下工具适用于 Linux 上标准的 `docker-compose.yml`、服务名 `xdesk-server` 和 `./data:/app/data` 绑定挂载，可选标准网络叠加文件。需要 Python 3、Docker Compose v2（支持 `up --wait`），以及能保留文件权限和属主的执行身份。Linux 上目录通常属于 UID 10001，需由具有相应权限的管理员执行。确认现有配置与正在运行的容器相符，备好外部证书、环境变量及原有密钥，预留旧镜像、数据快照和恢复副本所需磁盘。不要在维护时切换 Compose 项目名或 Docker 上下文。

在原部署目录操作。若缺少工具，从目标版本的源码包取出 [scripts/xdesk-maintenance.py](../scripts/xdesk-maintenance.py) 放到同名路径。目标标签必须是已发布、支持预检的版本。以管理员界面显示的稳定版为准。下面的 `v0.6.4` 仅作格式示例。

| 来源 | `--source` | 如何匹配版本 |
| --- | --- | --- |
| Git 仓库 | `git` | 从 `origin` 获取指定标签，在临时工作树中构建，当前分支不变。 |
| 源码包 | `archive` | 将目标源码解压到 `XDesk-0.6.4/`，工具先核对该目录的 `config/release.json`。 |
| 官方镜像 | `image` | 拉取去掉 `v` 的明确镜像标签。 |

**先检查，暂不停机。** 三种来源都会核对候选程序版本，在禁用网络的候选容器中只读检查包含已提交 WAL 的临时数据库副本。检查结果可能包含主机名和账号名。

```bash
target=v0.6.4
python3 scripts/xdesk-maintenance.py check "$target" --source git
```

**确认维护窗口和受影响设备的恢复方式后再执行。** 工具保存正在运行的镜像、Compose 文件、`.env` 与 `tls/`，停服后复制完整数据目录并检查权限、完整性和外键。备份失败时尝试启动原容器。成功后打印备份目录及恢复命令，将已核对的镜像固定在工具管理的 `docker-compose.override.yml`，等待新版健康检查。`--prepared` 仅表示已安排恢复，不替代任何本机授权。

```bash
python3 scripts/xdesk-maintenance.py upgrade "$target" --source git --prepared
```

升级后核对 `/api/health` 的版本、数据库结构、证书、用户登录、设备授权、转发规则、真实画面与输入。保留备份和脚本打印的路径。原部署若显式用了多个 `-f`，以后重建必须继续加载固定镜像文件，避免重新构建旧源码。

```bash
# 仅适用于使用维护工具固定过镜像的标准模式
docker compose -f docker-compose.yml -f docker-compose.standard.yml -f docker-compose.override.yml up -d --no-build --pull never xdesk-server
```

**回退会将业务状态恢复到备份时间。** 使用脚本实际打印的目录名替换示例，确认没有需要先导出的写入。工具先校验备份并加载原镜像，再停服并把当前数据和配置保存在备份目录下的 `restore.*/after-upgrade/` 中，不会合并后续写入。还需还原部署目录之外的配置和配套客户端，核对升级后撤销过的授权。

```bash
python3 scripts/xdesk-maintenance.py restore xdesk-backup.XXXXXXXX --confirm
```

**自定义部署或手工回退。** 命名卷、远程 Docker、非标准配置、现有自定义 override 和外部密钥管理需按部署实际处理。独立二进制或绑定目录可在停服后使用下方流程。先停止服务、保留旧程序或镜像及外部配置，再完整复制，不能在运行中只复制主库。

```bash
set -eu
umask 077
backup=$(mktemp -d ./xdesk-backup.XXXXXXXX)
cp -a data "$backup/data"
test "$(sqlite3 "$backup/data/xdesk.db" 'PRAGMA integrity_check;')" = ok
printf 'Backup %s\n' "$backup"
```

保留上一步的 `backup`。需要手工恢复时，先停服，再执行下列命令，切回对应旧程序和配置后启动。

```bash
test -s "${backup:?}/data/xdesk.db"
test ! -e "$backup/after-upgrade"
mv data "$backup/after-upgrade"
cp -a "$backup/data" data
```

[历史版本升级测试](../scripts/test-server-upgrade.py)从旧标签建立临时数据库，复验预检、迁移和回退。[维护脚本测试](../scripts/test-xdesk-maintenance.py)使用真实 SQLite 和模拟 Docker 命令。Linux CI 已配置容器复验。在一次性隔离 Linux 主机上以 root 身份执行 `python3 scripts/test-compose-lifecycle.py --run-isolated`，用当前源码构建两份独立标记的镜像验证容器切换、登录、证书和恢复。该项与历史版本迁移分别记录。

---

## 端口说明

| 端口 | 协议 | 用途 |
| --- | --- | --- |
| `8080` | TCP | Web 控制端、REST API、WebSocket 信令与单端口中转（`/ws/relay`） |
| `8080` | UDP | 标准模式的内置 STUN / TURN 入口 |
| `49152-49252` | UDP | 标准模式的 TURN 中继媒体转发端口段 |

---

## 自定义端口与 HTTPS / TLS 配置

### 自定义宿主机端口（例如改用 `18080`）

在 `.env` 设置 `XDESK_PUBLIC_HOST` 为公网域名或 IP。以下命令在标准模式中将 HTTP 和 STUN/TURN 的宿主机端口同时映射到 `18080`。

```bash
XDESK_PORT=18080 docker compose -f docker-compose.yml -f docker-compose.standard.yml up -d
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
| `XDESK_INSTALLERS_DIR` | 空 | 可选的桌面安装包父目录。设置后仅提供[校验通过的同版文件](#提供同版桌面安装包)。 |
| `XDESK_DISABLE_TURN` | 独立程序和标准模式为 `false`，极简 Compose 为 `true` | 设为 `true` 可停用内置 STUN/TURN，仅下发显式配置的地址 |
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

双因素认证表在结构 7 引入。完整迁移顺序和恢复要求见[升级与数据备份](#升级与数据备份)。先更新所有登录客户端，再由用户在「会话与安全」管理双因素认证。验证器使用基于时间的 6 位验证码，每 30 秒更新。已使用的时间步不可重复验证，请保持设备时间同步。启用和关闭时会撤销其他登录会话，被控端也可能需要重新登录。

验证器密钥经服务器密钥派生的密钥加密保存。请独立保管服务端密钥和 8 个一次性恢复码。若使用默认配置，签名密钥与密文同在数据库内，应严格限制备份访问。更换 `XDESK_JWT_SECRET` 会使原验证器密钥无法解密，轮换前先关闭双因素认证，轮换后重新绑定。若已更换，可用未使用的恢复码分别登录和关闭认证，再重新设置。命令行 Host 使用密码登录时通过 `XDESK_OTP` 提供当次验证码，无人值守启动应使用[独立设备凭据](user-guide.md#被控端凭据与-windows-系统服务)。

同源 HTTPS 浏览器登录后，服务端以 `Secure`、`HttpOnly`、`SameSite=Strict` Cookie 保存会话凭证。网页只记录会话编号，请求需同时提交匹配的 `X-XDesk-Session`。反向代理应保留原始 Host（包含非标准端口），不要放宽跨域请求头。旧会话请退出并经 HTTPS 重新登录。HTTP 兼容入口、桌面及移动客户端仍使用 Bearer，请在公网部署中启用 HTTPS。

## 被控端本机确认

在交互式桌面上，为独立 Host 的启动参数追加 `--confirm-connections` 或设置 `XDESK_CONFIRM_CONNECTIONS=true`，可要求每次新建桌面、文件或终端连接前在本机确认。默认关闭。20 秒内未批准、已有弹窗、客户端取消或系统无法显示确认窗口时拒绝连接。Linux 需要 Zenity，macOS 使用系统对话框，Windows 需要可交互的 PowerShell 桌面。无人值守服务不应依赖交互弹窗。

开启此模式时停用独立预览、端口转发、远程电源命令和后台直连升级；保留已批准的连接。部分控制端可能在提示到期前已超时。此选项不控制唤醒包或设备更新任务。
