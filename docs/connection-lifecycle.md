# 串流连接状态与恢复

连接时先区分服务可达、设备在线、画面可见和输入可用。服务端健康检查只说明服务可达。设备在线来自 Host 信令连接，无法证明操作系统已允许采集和控制。控制端进入会话后才检查实际画面和输入通道。

## Web 和桌面 WebView

每个 WebRTC 尝试独占一个[状态机](../web/src/lib/directLifecycle.ts)。[浏览器适配层](../web/src/lib/directRoute.ts)读取实时连接状态，管理首帧回调和该尝试的计时器。[会话编排](../web/src/hooks/useStreamConnection.ts)管理授权、信令、路线选择、中继和重新拨号。音视频统计不能单独开启输入。

| 阶段 | 进入条件 | 退出条件或操作 |
| --- | --- | --- |
| `negotiating` | 建立新的 RTC 尝试 | 发送邀请后等待连接，默认 5 秒，指定 TURN 时 8 秒。超时切换 WS 中继 |
| `waiting-video` | 传输已连接，尚未见到本次视频流的首帧 | 等待画面。恢复检查交给 [VideoWatch](../web/src/lib/videoWatch.ts) |
| `waiting-input` | 画面已就绪，控制所需的两个通道尚未全部打开 | 主连接等待 2.5 秒，超时切换中继。等待时不转发输入，也不缓存按键供稍后重放 |
| `verifying` | 后台候选的画面、输入和控制通道均就绪 | 核实直连路径、编码偏好和当前操作状态，再次确认通道与画面归属。失败时保留现有中继 |
| `viewing` | 画面已就绪且用户选择了仅观看，或设备只支持投屏 | 不发送键鼠。恢复控制时重查两个输入通道 |
| `controlling` | 传输已连接，画面可见，`ctrl-reliable` 与 `input-rt` 均可用 | 首个按键即可发送。通道关闭时切换路线 |
| `interrupted` | 主连接短暂断开 | 立即停止输入。3 秒内恢复后重新核对画面与通道，控制模式发送输入重置并请求关键帧。超时切换中继 |
| `fallback`、`closed` | 尝试失败或已被回收 | 当前尝试不再接受任何状态推进。新通道和新计时器属于下一次尝试 |

首帧可以早于传输连接或数据通道到达。只要仍是同一视频流，就保留这一次呈现记录，静态桌面无需产生第二帧。后台候选总预算为 12 秒，传输连接后的验证和画面等待共用最多 2.5 秒。新建 WS 中继也要等首帧。恢复已呈现过画面的备用中继时，会请求关键帧并重新同步偏好。

## 错误原因与各端行为

Web 和桌面 WebView 的[信令错误分类](../web/src/lib/connectionIssue.ts)与原生 Viewer、Android 的[信令错误分类](../server/internal/viewer/connection_issue.go)使用相同的协议错误码。下表适用于当前会话的信令消息。后台直连探测被拒绝时，仅放弃该次探测，保留仍可用的中继。切换到直连后收到明确拒绝，则结束整个会话，防止备用中继自动恢复控制。

| 协议事件或错误码 | 自动重试 | 建议操作 |
| --- | --- | --- |
| `target_offline`、`device_offline` | 是 | 确认远端开机、联网且正在运行 XDesk |
| `host_remote_control_disabled` | 否 | 在远端「本机被控」确认允许当前账号控制，再重试 |
| `device_not_found` | 否 | 核对服务端地址和账号，刷新「我的设备」后重试 |
| `forbidden`、`unauthorized` | 否 | 检查服务端和登录账号，必要时重新登录 |
| `host.disconnect` | 否 | 远端已结束会话，先与远端用户确认，再从「我的设备」发起新连接 |
| 其他未识别的 `rtc.error` | 否 | 检查两端能否访问同一服务端，返回「我的设备」检查设备状态 |
| 信令握手不匹配或 `protocol.error` | 否 | 核对服务端地址和各端版本 |

临时离线和传输中断时，Web 按 3、6、12、24、30 秒退避，成功呈现后复位。原生端通常等待 3 秒重拨，直连丢失后可立即恢复或重建中继。临时协助使用一次性邀请，断开后需新的邀请。在 WebSocket 升级之前，原生 Viewer 与 Android 可读取 HTTP 状态。401 提示重新登录，403 提示核对账号和权限，426 提示检查版本，这三种情况都停止重试。429 和 503 保留重试。浏览器无法从 WebSocket 错误事件获取同等的 HTTP 状态。主机采集错误另由画面状态提示，需检查录屏权限、显示器或共享确认。

原生端由 [Go Viewer](../server/internal/viewer/session.go) 管理尝试和错误，[视频回调](../server/internal/viewer/video_watch.go)负责呈现确认。终止信令会话时，[桌面 Viewer](../server/cmd/xdesk-viewer/main.go) 的 `Start` 返回错误与 `OnError` 回调提供相同的中英文操作提示。Android 通过 [mobilecore](../server/pkg/mobilecore/mobilecore.go) 接收回调，并由 [StreamActivity](../mobile/android/app/src/main/java/com/xdesk/mobile/stream/StreamActivity.kt) 根据只读标志、会话和当前状态控制输入。

## 本机复验

安装 Web 依赖及 Playwright Chromium 后，在 `web` 目录执行。

```sh
npm run build
node --experimental-strip-types --test tests/direct-lifecycle.test.mjs tests/stream-readiness-ui.mjs tests/stream-upgrade-ui.mjs
```

状态机测试覆盖传输、首帧和两个通道的 24 种顺序。Chromium 使用可控事件验证首键、暂时离线、显式拒绝、迟到回调、只读切换以及中继回退。

在 `server` 目录运行原生端本机回环测试，检查两种语言的提示、离线后重拨、信令断线后重拨，以及直连切换前后的终止行为。

```sh
go test -race -count=1 -run 'Test(ViewerSignal|NativeDirectSignal|ProtocolMismatch|SignalingHandshakeError)' ./internal/viewer
```

实机断网、切网、休眠唤醒和按键到显示的延迟仍需按[性能验收方法](stream-performance.md)另行记录。
