# Android 构建

使用 JDK 17、Gradle 9.5.0、Android SDK Platform 37.1、Build Tools 36.0.0 和 NDK 27.2.12479018。Android Gradle Plugin 9.3.3 能读取 SDK 的第 4 版仓库 XML。项目使用插件内置的 Kotlin，并将 Compose 编译器插件固定为 2.2.10。

设置 `ANDROID_HOME` 后，在仓库根目录运行以下命令。构建 Go 库需要 Go 1.26 或更高版本。

```sh
ANDROID_NDK_HOME="$ANDROID_HOME/ndk/27.2.12479018" bash scripts/build-android-aar.sh
cd mobile/android
gradle :app:testDebugUnitTest :app:lintDebug :app:assembleDebug
```

使用 `gradle :app:assembleRelease` 验证 R8 和资源裁剪。Release 构建会读取 `xdeskcore.aar` 自带的 JNI 保留规则。未提供发布签名配置时会生成未签名 APK。

## 自建服务器

登录页输入无协议的地址时使用 HTTPS。「测试并保存」在服务端检测通过后切换地址。默认校验 Android 系统信任的证书链。连接自签名证书 HTTPS 服务时，点击「查看自签名证书」，通过其他可信渠道向管理员核对 SHA-256 指纹。选择「已核对，指纹一致」后再点「测试并保存」。只有检测成功才会固定该 HTTPS 地址的证书，API 与原生串流共用此设置。证书更换后需要在编辑区先选择「恢复系统证书校验」，再读取并核对新指纹。旧版曾忽略证书校验的会话需重新登录。使用 HTTP 时，填入完整的 `http://` 地址并选择「测试并保存」。通过测试并保存的地址才允许通过 HTTP 发送密码与会话数据。

Android 17 及以上需要用户授权才能访问局域网。连接内网服务器时可在登录页授权。使用公网服务器时，也可在账号设置的传输方式下启用局域网直连。拒绝授权后仍可连接公网服务器。

## 同账号连接与本地回归

修改 Go 协议或设备验证逻辑后重新生成 AAR，再运行上面的 Android 构建和测试。可在 `server` 目录执行 `go test -race ./pkg/mobilecore` 和 `CGO_ENABLED=0 go test ./cmd/xdesk-server -run '^TestMobileAccountPairing$'`，验证同账号登录、只读中继、跨账号拒绝、停止共享后拒绝观看和直连信令。

- 新装或从旧版升级后，在被控电脑上选择「允许同账号控制本机」或「两者都需要」，确认系统权限。在手机上连接同一服务器并登录相同账号，选择在线电脑，点「连接」、仅观看或「应用与游戏」即可。
- 在 Android 上点「开始共享」并确认系统投屏授权。同账号设备可在设备列表点击「观看屏幕」。Android 共享仅支持观看，停止共享后观看结束。每次共享都需要再次授权并生成独立临时密钥。
- 从设备列表发起连接或在串流界面点「重连」时，都会重新验证同账号访问权限。Android Keystore 保护自动获取的连接密钥，按服务器、账号和设备隔离，不读取旧版手动记录。服务端或被控设备版本不支持时会提示更新并重新确认授权。网络、授权或设备验证失败时终止本次连接。
- 真机验收需确认同账号连接无密钥弹窗、旧版服务提示升级、取消投屏授权后未开始共享、停止共享后无法继续观看、切换账号后不沿用原有连接信息。本机回环与 JVM 测试不覆盖 Android 系统弹窗、系统密钥库和 MediaProjection。
