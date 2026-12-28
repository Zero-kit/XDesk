# 用户偏好与规则同步

**状态：账号偏好、转发模板与按键方案已实现并通过联调。Android 按键编辑使用条目版本约束并在冲突后刷新。**

[总体架构](../DESIGN.md) · [工程规范与发布契约](engineering-standards.md) · [设备更新管理](update-channel-policy.md) · [本地端口转发](port-forward.md)

## 1. 设计目标与同步边界

遵循「零配置、只登账号」与「不考虑历史兼容」原则，将**跟随用户（人）走**的个人偏好、设备收藏、端口转发规则模板与移动端按键方案纳入服务端同步；同时严格守住**跟随单台设备（机）走**的安全边界、硬件能力与运行态，避免跨设备错乱或安全外泄。

### 1.1 纳入服务端同步的范围

| 同步域 | 具体内容 | 同步粒度 |
| --- | --- | --- |
| **账号级标量偏好** | 串流核心习惯（`quality`、`abr_enabled`、`fps_cap`、`chroma`、`default_audio_on`、`desktop_clipboard_mode`、`smart_mouse_mode`、`touch_mode`、`cmd_ctrl_swap`）、界面外观与引导（`theme`、`language`、`onboarding_completed`、`stream_hint_seen`）；可选账号默认策略（`default_show_host_sessions`、`default_lock_on_disconnect`） | 按字段增量 `PATCH`（未显式设置保持 `NULL`，沿用各端默认值） |
| **用户 × 设备偏好** | 设备星标 `favorite`、最近连接时间 `last_connected_at`、单设备串流覆盖（`stream_quality`、`stream_fps_cap`、`stream_chroma`、`stream_smart_mouse`、`stream_touch_mode`） | 按 `(user_id, device_id)` 独立行 |
| **控制端端口转发规则模板** | 规则名称、目标 `device_id`、`local_port`、`target_host`、`target_port`、`protocol` | 按规则 `id` 独立增删改 |
| **Android 虚拟游戏按键方案** | 按设备/通用方案保存的 `profile`、显示开关、横竖屏（`wide` / `tall`）按键数组（含 `WASD` 组合控件）与透明度 `opacity` | 按方案 `id` 独立增删改 |

> 设备分组（`group_name`）与备注（`notes`）已在 `devices` 表同步，更新渠道已在 [设备更新管理](update-channel-policy.md) 同步，本文档不重复定义。

### 1.2 严禁同步到服务端的配置（本机边界红线）

- **被控端安全权限与防火墙**：`allow_remote_control`、`allow_terminal`、`disable_files`、`privacy_screen`、`port_forward`（被控端转发开关及 CIDR / 端口白名单）。这些设置不进入偏好同步，也不应用到另一台机器。现有设备注册与状态上报继续按单设备处理。
- **被控端硬件与本机环境**：`encoder`（NVENC / AMF / QSV / VideoToolbox）、`virtual_display` 及分辨率/刷新率、`input_injection`、`auto_start`、`launchers`（本机应用与 Steam 路径）。
- **控制端硬件、网络与运行态**：`codec`、`hdr10`、`transportMode`、`unadjustedMovement`、`pollingAggregationMs`、`keyboardLock`、`webClipboardMode`、文件传输限速、**端口转发的运行态开关（`enabled` / `listening`）与 `listen_all_ipv4`（`0.0.0.0`）**。
- **视频码率上限** `videoLimitKbps` 仅保存在当前控制端，单位为 kbps。`0` 表示跟随画质档位。正值随串流会话发给被控端，直连和中转均适用，不写入账号或单设备偏好。
- **几何位置与本地凭据**：串流 HUD 停靠位置、性能面板停靠角、Android 悬浮球坐标、`custom_server_url`、设备身份凭据、本地更新包缓存。

---

## 2. 跨端字段映射与默认值

为避免空账号或单端首次登录强行覆盖另一端的平台默认值（例如 Web 默认 120 FPS 与 Android 默认 60 FPS），`user_preferences` 的偏好列一律允许 `NULL`。字段为 `NULL` 时，各端保留自身默认值；仅在用户显式修改后才写入具体值并跨端同步。

| 云端字段 | Web / 桌面端 | Android | 云端为 `NULL` 时各端默认值 |
| --- | --- | --- | --- |
| `quality` | 读写（`eco / balanced / original`） | 读写（`eco / balanced / original`） | 全端 `balanced` |
| `abr_enabled` | 读写（布尔） | 读写（布尔） | 全端 `true` |
| `fps_cap` | 读写（`30 / 60 / 120 / 144`） | 读写（`30 / 60 / 120 / 144`） | Web/桌面 `120`，Android `60` |
| `chroma` | 读写（`420 / 444`） | 读写（映射 `chroma444` 布尔） | 全端 `420`（`chroma444=false`） |
| `default_audio_on` | 读写（布尔） | 读写（映射 `audioEnabled`） | 全端 `true` |
| `desktop_clipboard_mode` | 读写（`text_only / text_image / off`） | 仅读（`off` 时禁用；其他值允许本机开关决定是否启用；Android 改开关只写本机） | Web/桌面 `text_image`；Android `true` |
| `smart_mouse_mode` | 读写（`auto / relative / absolute`） | 读写（`auto / relative / absolute`） | 全端 `auto` |
| `touch_mode` | 不读写（忽略） | 读写（`trackpad / direct`） | Android `trackpad` |
| `cmd_ctrl_swap` | 读写（`auto / on / off`） | 不读写（忽略） | Web/桌面 `auto` |
| `theme` | 读写（`system / light / dark`） | 读写（`system / light / dark`） | 全端 `system` |
| `language` | 读写（`auto / zh / en`） | 读写（`auto / zh / en`） | 全端 `auto` |
| `onboarding_completed` | 读写（布尔） | 不读写（忽略） | Web/桌面 `false` |
| `stream_hint_seen` | 读写（布尔） | 读写（`usage_guide.stream_hint_seen`） | 全端 `false` |

> 单设备覆盖表 `user_device_preferences` 的 `stream_quality`、`stream_fps_cap`、`stream_chroma`、`stream_smart_mouse` 由 Web、桌面和 Android 共用。Android 另用 `stream_touch_mode` 保存触控板或直触模式。

Android 优先使用单设备帧率 `stream_fps_cap`，没有覆盖时读取账号 `fps_cap`，两者都为空时使用 60 FPS。30 FPS 与其他档位使用相同的同步规则。智能鼠标也按单设备、账号、平台默认的顺序读取。

---

## 3. 数据模型（SQLite 事务迁移）

按实体语义拆分为 4 张独立表，并在 `users` 表增加账号级单调同步版本号 `sync_rev`，统一驱动全账号增量拉取与排序。

### 3.1 账号级同步版本号：`users.sync_rev`

- `users` 表新增：`sync_rev INTEGER NOT NULL DEFAULT 0`。
- **强一致递增规则**：以下任意操作都必须在**同一 SQLite 事务**内执行 `UPDATE users SET sync_rev = sync_rev + 1 WHERE id = ?`：
  1. 修改 `user_preferences`；
  2. 新增或修改 `user_device_preferences`；
  3. 新增、修改或删除 `user_port_forward_rules`；
  4. 新增、修改或删除 `user_touch_layouts`；
  5. 删除设备（`DELETE FROM devices`）触发 `user_device_preferences` / `user_port_forward_rules` 级联删除，或 `user_touch_layouts.device_id` 置空时。
- 各子表自身的 `rev` 仅用于单条记录排查与幂等校验，**跨端判断是否需要拉取新数据统一以 `users.sync_rev` 为准**。

### 3.2 `user_preferences`（账号级标量偏好）

| 字段 | 类型与约束 | 说明 |
| --- | --- | --- |
| `user_id` | `TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE` | 归属账号 |
| `quality` | `TEXT NULL` | `eco` / `balanced` / `original` |
| `abr_enabled` | `INTEGER NULL` | `0` / `1` |
| `fps_cap` | `INTEGER NULL` | `30` / `60` / `120` / `144` |
| `chroma` | `TEXT NULL` | `420` / `444` |
| `default_audio_on` | `INTEGER NULL` | `0` / `1` |
| `desktop_clipboard_mode` | `TEXT NULL` | `text_only` / `text_image` / `off` |
| `smart_mouse_mode` | `TEXT NULL` | `auto` / `relative` / `absolute` |
| `touch_mode` | `TEXT NULL` | `trackpad` / `direct` |
| `cmd_ctrl_swap` | `TEXT NULL` | `auto` / `on` / `off` |
| `theme` | `TEXT NULL` | `system` / `light` / `dark` |
| `language` | `TEXT NULL` | `auto` / `zh` / `en` |
| `onboarding_completed` | `INTEGER NULL` | `0` / `1` |
| `stream_hint_seen` | `INTEGER NULL` | `0` / `1` |
| `rev` | `INTEGER NOT NULL DEFAULT 0` | 标量偏好修订号 |
| `updated_at` | `INTEGER NOT NULL DEFAULT 0` | Unix 秒级时间戳 |

- 若后续引入被控端账号默认策略（如 `default_show_host_sessions`、`default_lock_on_disconnect`），复用 [设备更新管理](update-channel-policy.md#3-两层渠道模型账号默认--单设备覆盖) 相同的「账号默认 + 单设备覆盖」模型，不另建第二套策略体系。

### 3.3 `user_device_preferences`（用户 × 设备偏好）

| 字段 | 类型与约束 | 说明 |
| --- | --- | --- |
| `user_id` | `TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE` | 归属账号 |
| `device_id` | `TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE` | 目标设备（删设备自动级联清理） |
| `favorite` | `INTEGER NOT NULL DEFAULT 0` | 星标收藏 |
| `last_connected_at` | `INTEGER NOT NULL DEFAULT 0` | 最近连接 Unix 毫秒时间戳 |
| `stream_quality` | `TEXT NULL` | 单设备画质覆盖；`NULL` 跟随账号默认 |
| `stream_fps_cap` | `INTEGER NULL` | 单设备帧率可选 `30` / `60` / `120` / `144`，`NULL` 跟随账号默认 |
| `stream_chroma` | `TEXT NULL` | 单设备色度覆盖；`NULL` 跟随账号默认 |
| `stream_smart_mouse` | `TEXT NULL` | Web、桌面和 Android 单设备鼠标模式覆盖，`NULL` 跟随账号默认 |
| `stream_touch_mode` | `TEXT NULL` | Android 单设备触控模式覆盖；`NULL` 跟随账号默认 |
| `rev` | `INTEGER NOT NULL DEFAULT 0` | 记录修订号 |
| `updated_at` | `INTEGER NOT NULL DEFAULT 0` | Unix 秒级时间戳 |

- 主键：`PRIMARY KEY (user_id, device_id)`。
- 并发规则：`last_connected_at` 更新固定使用 `MAX(last_connected_at, excluded.last_connected_at)`，保证多端连接记录只进不退；单设备串流覆盖字段允许显式传 `null` 恢复跟随账号默认。

### 3.4 `user_port_forward_rules`（控制端端口转发规则模板）

| 字段 | 类型与约束 | 说明 |
| --- | --- | --- |
| `id` | `TEXT PRIMARY KEY` | 规则唯一 ID（UUID） |
| `user_id` | `TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE` | 归属账号 |
| `device_id` | `TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE` | 目标被控设备（删设备自动级联清理） |
| `name` | `TEXT NOT NULL DEFAULT ''` | 规则名称（≤ 64 字符） |
| `local_port` | `INTEGER NOT NULL` | 建议本地监听端口（`1–65535`） |
| `protocol` | `TEXT NOT NULL DEFAULT 'tcp'` | 转发协议，`tcp` 或 `udp` |
| `target_host` | `TEXT NOT NULL DEFAULT ''` | 远端目标主机（空串表示远端回环 `127.0.0.1`） |
| `target_port` | `INTEGER NOT NULL` | 远端目标端口（`1–65535`） |
| `rev` | `INTEGER NOT NULL DEFAULT 1` | 规则修订号 |
| `created_at` | `INTEGER NOT NULL` | 创建时间 |
| `updated_at` | `INTEGER NOT NULL` | 更新时间 |

- 索引：`CREATE INDEX idx_user_port_forward_rules_owner ON user_port_forward_rules(user_id, device_id)`。
- 数量上限：单用户最多 **200** 条规则。

### 3.5 `user_touch_layouts`（Android 虚拟游戏按键方案）

| 字段 | 类型与约束 | 说明 |
| --- | --- | --- |
| `id` | `TEXT PRIMARY KEY` | 方案唯一 ID（UUID） |
| `user_id` | `TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE` | 归属账号 |
| `device_id` | `TEXT NULL REFERENCES devices(id) ON DELETE SET NULL` | 绑定设备（可空表示通用方案） |
| `profile` | `INTEGER NOT NULL DEFAULT 0` | 对应 Android 方案槽位（`0` 动作游戏 / `1` 办公快捷 / `2` 自定义） |
| `name` | `TEXT NOT NULL` | 方案名称（≤ 64 字符） |
| `enabled` | `INTEGER NOT NULL DEFAULT 0` | 是否默认展开该设备的虚拟按键层 |
| `selected` | `INTEGER NOT NULL DEFAULT 0` | 当前设备绑定下选中的方案 |
| `layout_json` | `TEXT NOT NULL` | 结构化双方向布局 JSON（≤ 64 KB） |
| `rev` | `INTEGER NOT NULL DEFAULT 1` | 方案修订号 |
| `updated_at` | `INTEGER NOT NULL` | 更新时间 |

- `layout_json` 规范结构（对齐 [GameKeyOverlay.kt](../mobile/android/app/src/main/java/com/xdesk/mobile/stream/GameKeyOverlay.kt) 现有存储）：
  ```json
  {
    "wide": {
      "opacity": 75,
      "keys": [
        { "combo": "WASD", "x": 0.09, "y": 0.78, "size": 126 },
        { "combo": "CTRL+C", "x": 0.15, "y": 0.84, "size": 56 }
      ]
    },
    "tall": {
      "opacity": 75,
      "keys": []
    }
  }
  ```
  服务端校验：`opacity` 范围 `10–100`、`x/y` 范围 `0.0–1.0`、`size` 范围 `24–240`、`combo` 非空且长度 ≤ 32（兼容 `"WASD"` 组合摇杆与常规组合键），单方向最多 64 个控件。
- 每个方向缺失表示沿用内置布局，显式空 `keys` 表示用户清空按键。同一个设备绑定或通用绑定最多一个 `selected=true` 的方案。选择方案时在同一写事务内取消该绑定此前的选择，卸载重装后可从快照恢复。删除设备时，它的方案转为通用方案，清除原来的选中状态，保留既有通用方案的选择。
- 索引：`CREATE INDEX idx_user_touch_layouts_owner ON user_touch_layouts(user_id)`。
- 数量上限：单用户最多 **50** 套方案。

---

## 4. 端口转发「云端模板 + 本机运行态」分离与运行中变更规则

> **边界说明**：本节约束的是**控制端规则模板**的默认行为（默认未启动、默认仅监听 `127.0.0.1`），它与**被控端**转发权限默认策略（如被控端默认允许「本机与局域网」）是两套完全独立的设置，互不影响。

控制端按 `(serverUrl, userId)` 维度在本地维护 `local_forward_runtime`（按 `rule_id` 索引）：

```json
{
  "<rule_id>": {
    "enabled": false,
    "listen_all_ipv4": false,
    "local_port_override": null
  }
}
```

目标 `device_id` 在模板创建后固定。改目标设备时新建模板并删除旧模板。

1. **新模板默认关闭、默认仅回环**：新同步到某台电脑的规则永远默认 `enabled = false`、`listen_all_ipv4 = false`（仅绑定 `127.0.0.1`），绝不因 A 电脑开启了 `5432` 而导致 B 电脑一登录就抢占本地端口或在公共 Wi-Fi 暴露 `0.0.0.0`。
2. **云端编辑对本机运行中转发的处理（禁止静默改道）**：
   - 现有控制器 `Controller.Save` 在保存时会直接更新运行中目标或换绑监听端口，**云端同步落地不得直接复用这条静默热改路径**；
   - **仅修改 `name`**：直接更新本地模板展示，不中断运行中的转发；
   - **修改 `target_host`、`target_port`，或修改未被本机 `local_port_override` 覆盖的 `local_port`**：如果该规则在本机正处于运行中，控制端必须**立即停止旧监听并关闭已建立的转发连接及启动中的连接、将本机 `enabled` 置为 `false`，并在界面提示「规则已在其他设备更新，请确认目标后重新启用」**，绝不静默把流量导向新目标或换绑端口。
   - **仅修改 `protocol`**：运行中的规则释放旧监听和会话，使用新协议重新启用。
3. **端口冲突本机覆盖**：若 B 电脑本地 `local_port` 已被占用，允许仅在本机设置 `local_port_override`，不污染云端模板。
4. **删除与级联清理**：规则在云端被删除（或关联设备被删除）后，控制端收到同步时自动停止本地监听并删除对应 `local_forward_runtime` 条目。
5. **不绕过被控端防火墙**：云端规则只是发起端书签，发起转发时仍须通过被控端本机的端口转发开关、CIDR 白名单与端口范围校验（见 [本地端口转发](port-forward.md)）。

---

## 5. API 与实时同步契约

所有接口均挂在现有 `auth.Middleware` 之下，严格按 `claims.UserID` 隔离；涉及 `device_id` 的写入必须校验该设备属于当前用户。

### 5.1 聚合拉取（登录 / 回到前台 / WS 重连）

- `GET /api/account/sync`
  - 在同一读事务读取版本与数据，返回当前账号的完整同步快照：
    - `sync_rev`（即 `users.sync_rev`，账号级唯一排序版本）
    - `preferences`（标量偏好对象，未设字段为 `null`）
    - `device_preferences`（数组）
    - `port_forward_rules`（数组）
    - `touch_layouts`（数组）

### 5.2 分域增量写入（所有写操作均返回最新 `sync_rev`）

| 接口 | 用途 | 并发与校验要点 |
| --- | --- | --- |
| `PATCH /api/account/preferences` | 修改账号级标量偏好 | 仅更新请求体中显式传入的字段；同一事务递增 `users.sync_rev` |
| `PATCH /api/account/device-preferences/:deviceId` | 更新星标、最近连接或单设备串流覆盖 | 校验 `deviceId` 归属；`last_connected_at` 取 `MAX`；支持传 `null` 清除覆盖；同一事务递增 `users.sync_rev` |
| `POST /api/account/port-forward-rules` | 新增转发规则模板 | 校验设备归属、端口 `1–65535`、单用户 200 条上限；写审计日志并递增 `users.sync_rev` |
| `PATCH /api/account/port-forward-rules/:id` | 更新单条转发规则模板 | 按 `user_id` + `id` 原子更新；写审计日志并递增 `users.sync_rev` |
| `DELETE /api/account/port-forward-rules/:id` | 删除单条转发规则模板 | 按 `user_id` + `id` 删除；写审计日志并递增 `users.sync_rev` |
| `POST / PATCH / DELETE /api/account/touch-layouts[/:id]` | Android 按键方案 CRUD | 校验 `layout_json` 结构与 64 KB 上限、单用户 50 套上限；递增 `users.sync_rev` |

模板写入返回 `{ "id": "...", "sync_rev": 12 }`，读取模板及其单行 `rev` 使用聚合快照。PATCH 可传 `expected_rev`，DELETE 可在查询参数中传入该版本。版本过期返回 `409 account_template_changed`，客户端刷新后再提交。按键方案的 `layout_json` 用于提交完整布局；日常编辑用 PATCH 的 `layout_directions` 按方向增量写入，由服务端在事务内保留另一方向。方向值为 `null` 时恢复内置布局，显式空 `keys` 仍表示用户清空按键。

### 5.3 WebSocket 实时广播（复用 `signaling/hub`）

- 任一写入、删除或设备级联清理事务提交成功后，服务端向同一 `user_id` 下所有在线控制端广播：
  ```json
  { "type": "account.sync", "scope": "preferences | device_preferences | port_forward_rules | touch_layouts | all", "sync_rev": 12 }
  ```
- 客户端分别记录已知服务端版本和本地已应用版本。PATCH 回包及 WS 通知只提高已知版本。客户端防抖拉取完整快照，只在应用快照后推进本地版本；迟到的旧快照、已切换账号的回包均丢弃。如已知版本仍高于所应用的版本，继续拉取。

---

## 6. 多账号缓存隔离、离线缓存与局部回滚

1. **本地缓存按 `(serverUrl, userId)` 严格隔离（不保留旧版兼容迁移）**：
   - 遵循 `DESIGN.md` 第一条「不考虑历史兼容」原则，**不提供旧版无命名空间本地偏好、旧本地转发规则或旧按键布局的迁移/导入逻辑**。
   - Web（`localStorage`）、桌面端（Tauri 配置）与 Android（`SharedPreferences`）的云同步缓存统一按 `(serverUrl, userId)` 命名空间隔离，切账号、切自托管服务端绝不串数据。
2. **离线与冷启动缓存**：
   - 本地快照仅用于冷启动首屏渲染与离线只读兜底；登录成功后直接以服务端 `GET /api/account/sync` 快照为准刷新本地缓存。
3. **乐观更新与字段级局部回滚**：
   - 乐观更新维护「本次修改的字段/条目补丁」，若接口失败，**仅撤销本次提交的字段或条目**（并与最新已确认的云端快照重放合并），绝不用旧整块快照覆盖另一端刚刚通过 WS 同步过来的改动，同时展示明确错误提示（`role="alert"` / `colors.danger`）。

---

## 7. 分批交付计划与验收标准

### 第一批：同步底座 + 高频偏好与设备星标
- 落地 `users.sync_rev` 与 4 张表 SQLite 事务迁移、`GET /api/account/sync`、`PATCH /api/account/preferences`、`PATCH /api/account/device-preferences/:deviceId`、删设备级联递增 `sync_rev` 与 `account.sync` WS 广播。
- Web、桌面端、Android 完成 `(serverUrl, userId)` 缓存隔离、局部回滚与字段映射接入。
- **验收标准**：
  1. **跨账号不串缓存**：同一浏览器切换账号 A / B 登录，各自的星标、串流偏好与引导状态完全隔离；
  2. **空账号不破坏平台默认值**：新账号先在桌面端改主题后，Android 登录仍保持默认 60 FPS 与 `trackpad`，不被强改 120 FPS；
  3. **多端并发修改**：桌面端改画质的同时手机端改星标或 `touch_mode`，互不覆盖，2 秒内通过 `sync_rev` 同步一致；单次写入失败回滚不抹掉对端刚同步的字段；
  4. **删除与级联同步**：删除一台设备后，`users.sync_rev` 递增，其他在线端收到广播后自动移除该设备的星标与偏好。

### 第二批：端口转发规则模板 + Android 按键方案
- 落地 `port-forward-rules` 与 `touch-layouts` 全套 CRUD 接口、结构校验与审计日志。
- 桌面端完成控制端「云端规则模板 + 本机 `local_forward_runtime`」分离改造与运行中变更保护；Android 完成 `GameKeyOverlay` 横竖屏双布局 + `opacity` + `WASD` 的云端读写。
- **验收标准**：
  1. **默认不抢端口、不暴露 `0.0.0.0`**：电脑 A 新增转发规则并开启 `0.0.0.0`，电脑 B 登录同一账号后可见模板，但默认处于未启动且仅监听 `127.0.0.1`；
  2. **云端改模板不静默改道**：电脑 B 正在运行某转发规则时，电脑 A 修改其 `name`，电脑 B 不断连；电脑 A 修改其 `target_host` / `target_port` / `local_port`，电脑 B 自动停止旧监听并提示用户确认后重新启用；电脑 A 删除规则后，电脑 B 自动停用并移除；
  3. **Android 重装完整恢复**：卸载重装 Android 并重新登录后，横屏（`wide`）、竖屏（`tall`）、透明度（`opacity`）及 `WASD` 组合控件全部完整恢复。

验收环境使用本地服务端、Edge 的独立会话、独立桌面控制进程和 Android 35 ARM64 模拟器。验证覆盖同页换号、实时同步和级联删除、转发运行中改名与停流，以及 Android 按键方案云端保存后卸载重装。重装后在串流界面分别检查了横竖屏按键和渲染透明度。
