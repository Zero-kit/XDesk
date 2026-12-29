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

## 设备配对与本地回归

修改 Go 协议或配对逻辑后重新生成 AAR，再运行上面的 Android 构建和测试。可在 `server` 目录执行 `go test -race ./pkg/mobilecore`，验证本机回环中继的移动控制端与屏幕共享端握手、工作区用途隔离、QUIC 和 WebRTC 信令。

- 共享 Android 屏幕前，在「账号」的屏幕共享区域选择「查看本机配对密钥」。通过可信渠道向控制端提供本机生成的密钥。不要在日志、问题报告或账号备注中粘贴密钥。
- 在控制端打开目标设备菜单中的「设备配对」，核对设备 ID 后一次输入三行密钥。串流和「应用与游戏」共用这台目标设备的配对信息。未配对时点击连接也会提示导入。
- 配对信息由 Android Keystore 保护，按服务器地址、账号、设备和角色隔离。更换共享端密钥时先停止共享，重新生成后在各控制端替换旧密钥。「忘记配对」仅删除本机保存的目标设备密钥。
- 本机回环与 JVM 测试不覆盖 Android 系统弹窗、系统密钥库和 MediaProjection。设备验收时还需确认配对对话框在录屏中不可见、重启后配对仍有效、更换密钥后旧控制端无法再连接。
